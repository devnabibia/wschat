package main

import (
	"database/sql"
	"encoding/base64"
	"os"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type profileResponse struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	AvatarURL   string `json:"avatar_url"`
}

type groupResponse struct {
	ID          int64     `json:"id"`
	Title       string    `json:"title"`
	MemberCount int       `json:"member_count"`
	LastMessage string    `json:"last_message"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type notificationResponse struct {
	ID             int64          `json:"id"`
	Kind           string         `json:"kind"`
	Actor           string         `json:"actor"`
	ConversationID *int64         `json:"conversation_id,omitempty"`
	Payload         map[string]any `json:"payload"`
	CreatedAt       time.Time      `json:"created_at"`
}

func (a *authServer) migrateFeatures() error {
	_, err := a.db.Exec(`
		ALTER TABLE users ADD COLUMN IF NOT EXISTS display_name TEXT NOT NULL DEFAULT '';
		ALTER TABLE users ADD COLUMN IF NOT EXISTS avatar_url TEXT NOT NULL DEFAULT '';
		ALTER TABLE conversations ADD COLUMN IF NOT EXISTS title TEXT NOT NULL DEFAULT '';
		ALTER TABLE conversations ADD COLUMN IF NOT EXISTS is_group BOOLEAN NOT NULL DEFAULT FALSE;
		ALTER TABLE conversations ADD COLUMN IF NOT EXISTS created_by BIGINT REFERENCES users(id) ON DELETE SET NULL;
		ALTER TABLE conversation_members ADD COLUMN IF NOT EXISTS role TEXT NOT NULL DEFAULT 'member';
		CREATE TABLE IF NOT EXISTS push_subscriptions (
            id BIGSERIAL PRIMARY KEY,
            user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
            endpoint TEXT NOT NULL UNIQUE,
            p256dh TEXT NOT NULL,
            auth TEXT NOT NULL,
            created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
            updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
        );
        CREATE INDEX IF NOT EXISTS push_subscriptions_user_idx ON push_subscriptions(user_id);
        		CREATE TABLE IF NOT EXISTS notifications (
			id BIGSERIAL PRIMARY KEY,
			user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			actor_id BIGINT REFERENCES users(id) ON DELETE SET NULL,
			conversation_id BIGINT REFERENCES conversations(id) ON DELETE CASCADE,
			message_id BIGINT REFERENCES messages(id) ON DELETE CASCADE,
			kind TEXT NOT NULL CHECK (kind IN ('message', 'group_invite')),
			payload JSONB NOT NULL DEFAULT '{}'::jsonb,
			read_at TIMESTAMPTZ,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE INDEX IF NOT EXISTS notifications_user_unread_idx
			ON notifications(user_id, created_at DESC) WHERE read_at IS NULL;
		CREATE OR REPLACE FUNCTION wschat_notify_message() RETURNS trigger AS $$
		BEGIN
			INSERT INTO notifications(user_id, actor_id, conversation_id, message_id, kind, payload)
			SELECT cm.user_id, NEW.sender_id, NEW.conversation_id, NEW.id, 'message',
			       jsonb_build_object('preview', left(NEW.body, 120))
			FROM conversation_members cm
			WHERE cm.conversation_id = NEW.conversation_id AND cm.user_id <> NEW.sender_id;
			RETURN NEW;
		END;
		$$ LANGUAGE plpgsql;
		DROP TRIGGER IF EXISTS wschat_message_notification ON messages;
		CREATE TRIGGER wschat_message_notification
			AFTER INSERT ON messages FOR EACH ROW EXECUTE FUNCTION wschat_notify_message();
	`)
	return err
}

func (a *authServer) featureRoutes(mux *http.ServeMux) {
	a.mediaRoutes(mux)
	mux.HandleFunc("/api/profile", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireAccount(w, r)
		if !ok { return }
		switch r.Method {
		case http.MethodGet:
			var p profileResponse
			err := a.db.QueryRow("SELECT id, username, display_name, avatar_url FROM users WHERE id=$1", u.ID).
				Scan(&p.ID, &p.Username, &p.DisplayName, &p.AvatarURL)
			if err != nil { writeAuthJSON(w, 500, map[string]string{"error":"could not load profile"}); return }
			writeAuthJSON(w, 200, p)
		case http.MethodPut:
			var in struct { DisplayName string `json:"display_name"`; AvatarURL string `json:"avatar_url"` }
			if decodeJSON(w, r, &in) != nil { writeAuthJSON(w, 400, map[string]string{"error":"invalid profile"}); return }
			in.DisplayName = strings.TrimSpace(in.DisplayName)
			in.AvatarURL = strings.TrimSpace(in.AvatarURL)
			if len(in.DisplayName) > 50 { writeAuthJSON(w, 400, map[string]string{"error":"display name must be 50 characters or fewer"}); return }
			if in.AvatarURL != "" {
				parsed, err := url.ParseRequestURI(in.AvatarURL)
				if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
					writeAuthJSON(w, 400, map[string]string{"error":"avatar URL must be a valid HTTPS URL"}); return
				}
			}
			_, err := a.db.Exec("UPDATE users SET display_name=$1, avatar_url=$2 WHERE id=$3", in.DisplayName, in.AvatarURL, u.ID)
			if err != nil { writeAuthJSON(w, 500, map[string]string{"error":"could not update profile"}); return }
			writeAuthJSON(w, 200, map[string]bool{"ok":true})
		default: http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	mux.HandleFunc("/api/groups", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireAccount(w, r)
		if !ok { return }
		switch r.Method {
		case http.MethodGet:
			rows, err := a.db.Query(`
				SELECT c.id, c.title,
				 (SELECT COUNT(*) FROM conversation_members cm2 WHERE cm2.conversation_id=c.id),
				 COALESCE(last.body,''), COALESCE(last.created_at,c.created_at)
				FROM conversations c
				JOIN conversation_members mine ON mine.conversation_id=c.id AND mine.user_id=$1
				LEFT JOIN LATERAL (SELECT body,created_at FROM messages WHERE conversation_id=c.id ORDER BY id DESC LIMIT 1) last ON TRUE
				WHERE c.is_group=TRUE ORDER BY COALESCE(last.created_at,c.created_at) DESC`, u.ID)
			if err != nil { writeAuthJSON(w, 500, map[string]string{"error":"could not load groups"}); return }
			defer rows.Close()
			out := []groupResponse{}
			for rows.Next() { var g groupResponse; if rows.Scan(&g.ID,&g.Title,&g.MemberCount,&g.LastMessage,&g.UpdatedAt)==nil { out=append(out,g) } }
			writeAuthJSON(w, 200, out)
		case http.MethodPost:
			var in struct { Title string `json:"title"`; Usernames []string `json:"usernames"` }
			if decodeJSON(w,r,&in)!=nil { writeAuthJSON(w,400,map[string]string{"error":"invalid group details"}); return }
			in.Title = strings.TrimSpace(in.Title)
			if len(in.Title)<2 || len(in.Title)>60 || len(in.Usernames)>49 { writeAuthJSON(w,400,map[string]string{"error":"group name must be 2-60 characters and contain at most 49 invited users"}); return }
			tx,err:=a.db.Begin(); if err!=nil { writeAuthJSON(w,500,map[string]string{"error":"could not create group"}); return }; defer tx.Rollback()
			var id int64
			if err=tx.QueryRow("INSERT INTO conversations(title,is_group,created_by) VALUES($1,TRUE,$2) RETURNING id",in.Title,u.ID).Scan(&id); err!=nil { writeAuthJSON(w,500,map[string]string{"error":"could not create group"}); return }
			if _,err=tx.Exec("INSERT INTO conversation_members(conversation_id,user_id,role) VALUES($1,$2,'admin')",id,u.ID); err!=nil { writeAuthJSON(w,500,map[string]string{"error":"could not add group owner"}); return }
			seen:=map[string]bool{}
			for _,name:=range in.Usernames {
				name=strings.TrimSpace(name); if name=="" || name==u.Username || seen[name] { continue }; seen[name]=true
				var memberID int64
				if err=tx.QueryRow("SELECT id FROM users WHERE username=$1",name).Scan(&memberID); err!=nil { writeAuthJSON(w,404,map[string]string{"error":"one or more invited users do not exist"}); return }
				if _,err=tx.Exec("INSERT INTO conversation_members(conversation_id,user_id) VALUES($1,$2)",id,memberID); err!=nil { writeAuthJSON(w,500,map[string]string{"error":"could not add group members"}); return }
				if _,err=tx.Exec("INSERT INTO notifications(user_id,actor_id,conversation_id,kind,payload) VALUES($1,$2,$3,'group_invite',jsonb_build_object('title',$4::text))",memberID,u.ID,id,in.Title); err!=nil { writeAuthJSON(w,500,map[string]string{"error":"could not notify group members"}); return }
			}
			if err=tx.Commit(); err!=nil { writeAuthJSON(w,500,map[string]string{"error":"could not save group"}); return }
			writeAuthJSON(w,201,map[string]int64{"id":id})
		default: http.Error(w,"method not allowed",http.StatusMethodNotAllowed)
		}
	})

	mux.HandleFunc("/api/groups/{id}/members", func(w http.ResponseWriter,r *http.Request) {
		u,ok:=a.requireAccount(w,r); if !ok{return}
		if r.Method!=http.MethodPost { http.Error(w,"method not allowed",405); return }
		id,err:=strconv.ParseInt(r.PathValue("id"),10,64); if err!=nil || id<1 { writeAuthJSON(w,400,map[string]string{"error":"invalid group"}); return }
		var admin bool
		if err=a.db.QueryRow("SELECT EXISTS(SELECT 1 FROM conversation_members WHERE conversation_id=$1 AND user_id=$2 AND role='admin')",id,u.ID).Scan(&admin); err!=nil || !admin { writeAuthJSON(w,404,map[string]string{"error":"group not found"}); return }
		var in struct { Username string `json:"username"` }
		if decodeJSON(w,r,&in)!=nil || !validUser.MatchString(in.Username) { writeAuthJSON(w,400,map[string]string{"error":"provide a valid username"}); return }
		var memberID int64
		if err=a.db.QueryRow("SELECT id FROM users WHERE username=$1",in.Username).Scan(&memberID); err!=nil { writeAuthJSON(w,404,map[string]string{"error":"user not found"}); return }
		_,err=a.db.Exec("INSERT INTO conversation_members(conversation_id,user_id) SELECT $1,$2 WHERE EXISTS(SELECT 1 FROM conversations WHERE id=$1 AND is_group=TRUE) ON CONFLICT DO NOTHING",id,memberID)
		if err!=nil { writeAuthJSON(w,500,map[string]string{"error":"could not add member"}); return }
		_,_ = a.db.Exec("INSERT INTO notifications(user_id,actor_id,conversation_id,kind,payload) VALUES($1,$2,$3,'group_invite',jsonb_build_object('title',(SELECT title FROM conversations WHERE id=$3)))",memberID,u.ID,id)
		writeAuthJSON(w,200,map[string]bool{"ok":true})
	})

	mux.HandleFunc("/api/notifications", func(w http.ResponseWriter,r *http.Request) {
		u,ok:=a.requireAccount(w,r); if !ok{return}
		if r.Method!=http.MethodGet { http.Error(w,"method not allowed",405); return }
		rows,err:=a.db.Query(`
			SELECT n.id,n.kind,COALESCE(actor.username,''),n.conversation_id,n.payload,n.created_at
			FROM notifications n LEFT JOIN users actor ON actor.id=n.actor_id
			WHERE n.user_id=$1 AND n.read_at IS NULL ORDER BY n.created_at DESC LIMIT 50`,u.ID)
		if err!=nil { writeAuthJSON(w,500,map[string]string{"error":"could not load notifications"}); return }
		defer rows.Close()
		out:=[]notificationResponse{}
		for rows.Next() { var n notificationResponse; var conversationID sql.NullInt64; var payload []byte
			if rows.Scan(&n.ID,&n.Kind,&n.Actor,&conversationID,&payload,&n.CreatedAt)==nil {
				if conversationID.Valid { v:=conversationID.Int64; n.ConversationID=&v }
				decodeNotificationPayload(payload,&n.Payload)
				out=append(out,n)
			}
		}
		writeAuthJSON(w,200,out)
	})

	mux.HandleFunc("/api/notifications/{id}/read", func(w http.ResponseWriter,r *http.Request) {
		u,ok:=a.requireAccount(w,r); if !ok{return}
		if r.Method!=http.MethodPost { http.Error(w,"method not allowed",405); return }
		id,err:=strconv.ParseInt(r.PathValue("id"),10,64); if err!=nil || id<1 { writeAuthJSON(w,400,map[string]string{"error":"invalid notification"}); return }
		result,err:=a.db.Exec("UPDATE notifications SET read_at=NOW() WHERE id=$1 AND user_id=$2",id,u.ID)
		if err!=nil { writeAuthJSON(w,500,map[string]string{"error":"could not update notification"}); return }
		count,_:=result.RowsAffected(); if count==0 { writeAuthJSON(w,404,map[string]string{"error":"notification not found"}); return }
		writeAuthJSON(w,200,map[string]bool{"ok":true})
	})

	mux.HandleFunc("/api/account", func(w http.ResponseWriter,r *http.Request) {
		u,ok:=a.requireAccount(w,r); if !ok{return}
		if r.Method!=http.MethodDelete { http.Error(w,"method not allowed",405); return }
		if !a.allowAuthAttempt(w,r,"delete-account",5) { return }
		var in struct { Password string `json:"password"` }
		if decodeJSON(w,r,&in)!=nil || in.Password=="" { writeAuthJSON(w,400,map[string]string{"error":"password confirmation is required"}); return }
		var record string
		if err:=a.db.QueryRow("SELECT password_hash FROM users WHERE id=$1",u.ID).Scan(&record); err!=nil || !verifyPassword(in.Password,record) { writeAuthJSON(w,401,map[string]string{"error":"password confirmation failed"}); return }
		tx,err:=a.db.Begin(); if err!=nil { writeAuthJSON(w,500,map[string]string{"error":"could not delete account"}); return }; defer tx.Rollback()
		_,_ = tx.Exec("DELETE FROM sessions WHERE user_id=$1",u.ID)
		if _,err=tx.Exec("DELETE FROM users WHERE id=$1",u.ID); err!=nil { writeAuthJSON(w,500,map[string]string{"error":"could not delete account"}); return }
		_,_ = tx.Exec("DELETE FROM conversations c WHERE NOT EXISTS(SELECT 1 FROM conversation_members cm WHERE cm.conversation_id=c.id)")
		if err=tx.Commit(); err!=nil { writeAuthJSON(w,500,map[string]string{"error":"could not finish account deletion"}); return }
		http.SetCookie(w,&http.Cookie{Name:sessionCookie,Value:"",Path:"/",HttpOnly:true,Secure:r.TLS!=nil||strings.EqualFold(r.Header.Get("X-Forwarded-Proto"),"https"),SameSite:http.SameSiteLaxMode,MaxAge:-1})
		writeAuthJSON(w,200,map[string]bool{"ok":true})
	})

	mux.HandleFunc("/api/push/key", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet { http.Error(w, "method not allowed", http.StatusMethodNotAllowed); return }
		if _, ok := a.requireAccount(w, r); !ok { return }
		key := strings.TrimSpace(os.Getenv("VAPID_PUBLIC_KEY"))
		if key == "" { writeAuthJSON(w, http.StatusServiceUnavailable, map[string]string{"error":"push notifications are not configured on the server"}); return }
		writeAuthJSON(w, http.StatusOK, map[string]string{"public_key":key})
	})

	mux.HandleFunc("/api/push/subscription", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireAccount(w, r); if !ok { return }
		switch r.Method {
		case http.MethodPost:
			var in struct {
				Endpoint string `json:"endpoint"`
				Keys struct { P256DH string `json:"p256dh"`; Auth string `json:"auth"` } `json:"keys"`
			}
			if decodeJSON(w, r, &in) != nil { writeAuthJSON(w, 400, map[string]string{"error":"invalid push subscription"}); return }
			endpoint, err := url.ParseRequestURI(in.Endpoint)
			if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" || len(in.Endpoint) > 2048 || len(in.Keys.P256DH) > 256 || len(in.Keys.Auth) > 128 {
				writeAuthJSON(w, 400, map[string]string{"error":"invalid push subscription"}); return
			}
			p256, e1 := base64.RawURLEncoding.DecodeString(in.Keys.P256DH)
			auth, e2 := base64.RawURLEncoding.DecodeString(in.Keys.Auth)
			if e1 != nil || e2 != nil || len(p256) != 65 || len(auth) < 16 || len(auth) > 32 {
				writeAuthJSON(w, 400, map[string]string{"error":"invalid push encryption keys"}); return
			}
			_, err = a.db.Exec(`INSERT INTO push_subscriptions(user_id,endpoint,p256dh,auth)
				VALUES($1,$2,$3,$4) ON CONFLICT(endpoint) DO UPDATE SET
				user_id=EXCLUDED.user_id,p256dh=EXCLUDED.p256dh,auth=EXCLUDED.auth,updated_at=NOW()`,
				u.ID, in.Endpoint, in.Keys.P256DH, in.Keys.Auth)
			if err != nil { writeAuthJSON(w, 500, map[string]string{"error":"could not save push subscription"}); return }
			writeAuthJSON(w, 201, map[string]bool{"ok":true})
		case http.MethodDelete:
			var in struct { Endpoint string `json:"endpoint"` }
			if decodeJSON(w, r, &in) != nil || in.Endpoint == "" { writeAuthJSON(w,400,map[string]string{"error":"subscription endpoint is required"}); return }
			if _, err := a.db.Exec("DELETE FROM push_subscriptions WHERE user_id=$1 AND endpoint=$2",u.ID,in.Endpoint); err != nil {
				writeAuthJSON(w,500,map[string]string{"error":"could not remove push subscription"}); return
			}
			writeAuthJSON(w,200,map[string]bool{"ok":true})
		default:
			http.Error(w,"method not allowed",http.StatusMethodNotAllowed)
		}
	})

}

func decodeNotificationPayload(raw []byte, out *map[string]any) {
	*out=map[string]any{}
	if len(raw)>0 { _ = json.Unmarshal(raw,out) }
}
