package main

import (
	"context"
	"embed"
	"encoding/json"
	"flag"
	"io/fs"
	"log"
	"net/http"
	_ "net/http/pprof"
	"net/url"
 "database/sql"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
 _ "github.com/lib/pq"
)

// The browser demo (HTML + compiled TypeScript client) lives inside the binary.
//
//go:embed web
var webFS embed.FS

var (
	upgrader = websocket.Upgrader{
		ReadBufferSize:  1024,
		WriteBufferSize: 1024,
		CheckOrigin: func(r *http.Request) bool {
			origin := r.Header.Get("Origin")
			if origin == "" { // CLI clients do not send Origin.
				return true
			}
			u, err := url.Parse(origin)
			return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
		},
	}
	validUser = regexp.MustCompile(`^[A-Za-z0-9_]{2,32}$`)
)

func main() {
	defaultAddr := os.Getenv("PORT")
	if defaultAddr == "" {
		defaultAddr = ":8080"
	} else if !strings.HasPrefix(defaultAddr, ":") {
		defaultAddr = ":" + defaultAddr
	}
	addr := flag.String("addr", defaultAddr, "listen address")
	flag.Parse()

	var auth *authServer
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		db, err := sql.Open("postgres", dsn)
		if err != nil { log.Fatal(err) }
		db.SetMaxOpenConns(20); db.SetMaxIdleConns(5); db.SetConnMaxLifetime(30*time.Minute)
		if err = db.Ping(); err != nil { log.Fatalf("database connection: %v", err) }
		auth = &authServer{db: db}
		if err = auth.migrate(); err != nil { log.Fatalf("database migration: %v", err) }
		if err = auth.migrateFeatures(); err != nil { log.Fatalf("social features migration: %v", err) }
		if err = auth.migrateMessagingLifecycle(); err != nil { log.Fatalf("message lifecycle migration: %v", err) }
		if err = auth.migrateMedia(); err != nil { log.Fatalf("media storage migration: %v", err) }
		defer db.Close()
	} else { log.Println("DATABASE_URL not set: account APIs are disabled") }
	hub := NewHub()
	pres := NewPresence(hub)
	if auth != nil { auth.hub = hub }

	mux := http.NewServeMux()
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		user := strings.TrimSpace(r.URL.Query().Get("user"))
		var account authAccount
		if auth != nil {
			var err error
			account, err = auth.currentAccount(r)
			if err != nil { http.Error(w, "authentication required", http.StatusUnauthorized); return }
			user = account.Username
		}
		if !validUser.MatchString(user) {
			http.Error(w, "user must be 2-32 letters, numbers, or underscores", http.StatusUnauthorized)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil { return }
		client := NewClient(user, conn, hub, pres)
		if auth != nil {
			client.authorizeTopic = func(topic string) bool {
				if !strings.HasPrefix(topic, "dm:") { return true }
				id, parseErr := strconv.ParseInt(strings.TrimPrefix(topic, "dm:"), 10, 64)
				if parseErr != nil || id < 1 { return false }
				var member bool
				queryErr := auth.db.QueryRow("SELECT EXISTS(SELECT 1 FROM conversation_members WHERE conversation_id=$1 AND user_id=$2)", id, account.ID).Scan(&member)
				return queryErr == nil && member
			}
		}
		client.Run()
	})
	if auth != nil {
		auth.routes(mux)
		auth.featureRoutes(mux)
		auth.messageLifecycleRoutes(mux)
		mux.HandleFunc("/api/ice-servers", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				w.Header().Set("Allow", http.MethodGet)
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			if _, ok := auth.requireAccount(w, r); !ok {
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(configuredICEServers(os.Getenv))
		})
	} else {
		mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "account service requires DATABASE_URL", http.StatusServiceUnavailable)
		})
	}
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/stats", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]int64{
			"active_connections": activeConns.Load(),
			"messages_fanned": messagesFanned.Load(),
			"slow_consumer_drops": droppedSlow.Load(),
		})
	})
	webRoot, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatal(err)
	}
	mux.Handle("/", http.FileServer(http.FS(webRoot)))

	srv := &http.Server{
		Addr:              *addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// pprof is intentionally bound to loopback, never the public interface.
	go func() {
		if err := http.ListenAndServe("localhost:6060", nil); err != nil && err != http.ErrServerClosed {
			log.Printf("pprof stopped: %v", err)
		}
	}()

	go func() {
		log.Printf("wschat listening on %s", *addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP server: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	log.Println("shutting down...")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("HTTP shutdown: %v", err)
	}
	hub.CloseAll()
}
