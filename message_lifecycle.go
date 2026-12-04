package main

import (
	"net/http"
	"strconv"
	"time"
)

// migrateMessagingLifecycle adds message lifecycle metadata without rewriting
// existing message rows. It is safe to run on every application startup.
func (a *authServer) migrateMessagingLifecycle() error {
	_, err := a.db.Exec(`
		ALTER TABLE messages ADD COLUMN IF NOT EXISTS edited_at TIMESTAMPTZ;
		ALTER TABLE messages ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ;
		CREATE TABLE IF NOT EXISTS message_receipts (
			message_id BIGINT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
			user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			delivered_at TIMESTAMPTZ,
			read_at TIMESTAMPTZ,
			PRIMARY KEY(message_id, user_id)
		);
		CREATE INDEX IF NOT EXISTS message_receipts_user_idx
			ON message_receipts(user_id, read_at);
	`)
	return err
}

func (a *authServer) messageLifecycleRoutes(mux *http.ServeMux) {
	// A sender may edit or soft-delete only their own message.
	mux.HandleFunc("/api/messages/{id}", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireAccount(w, r)
		if !ok { return }
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error":"invalid message id"})
			return
		}
		switch r.Method {
		case http.MethodPatch:
			var in struct { Body string `json:"body"` }
			if decodeJSON(w, r, &in) != nil {
				writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error":"invalid message"})
				return
			}
			if len(in.Body) == 0 || len(in.Body) > 4000 {
				writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error":"message must be 1-4000 characters"})
				return
			}
			var edited time.Time
			err = a.db.QueryRow(`UPDATE messages SET body=$1, edited_at=NOW()
				WHERE id=$2 AND sender_id=$3 AND deleted_at IS NULL
				RETURNING edited_at`, in.Body, id, u.ID).Scan(&edited)
			if err != nil {
				writeAuthJSON(w, http.StatusNotFound, map[string]string{"error":"message not found or cannot be edited"})
				return
			}
			writeAuthJSON(w, http.StatusOK, map[string]any{"ok":true,"edited_at":edited})
		case http.MethodDelete:
			result, err := a.db.Exec(`UPDATE messages SET body='This message was deleted', deleted_at=NOW()
				WHERE id=$1 AND sender_id=$2 AND deleted_at IS NULL`, id, u.ID)
			if err != nil {
				writeAuthJSON(w, http.StatusInternalServerError, map[string]string{"error":"could not delete message"})
				return
			}
			count, _ := result.RowsAffected()
			if count == 0 {
				writeAuthJSON(w, http.StatusNotFound, map[string]string{"error":"message not found or already deleted"})
				return
			}
			writeAuthJSON(w, http.StatusOK, map[string]bool{"ok":true})
		default:
			w.Header().Set("Allow", "PATCH, DELETE")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	// Mark all messages sent by other members in a conversation as delivered
	// and read by the authenticated member.
	mux.HandleFunc("/api/conversations/{id}/read", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireAccount(w, r)
		if !ok { return }
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		conversationID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || conversationID < 1 {
			writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error":"invalid conversation id"})
			return
		}
		var member bool
		if err = a.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM conversation_members WHERE conversation_id=$1 AND user_id=$2)`, conversationID, u.ID).Scan(&member); err != nil || !member {
			writeAuthJSON(w, http.StatusNotFound, map[string]string{"error":"conversation not found"})
			return
		}
		_, err = a.db.Exec(`
			INSERT INTO message_receipts(message_id,user_id,delivered_at,read_at)
			SELECT id,$2,NOW(),NOW() FROM messages
			WHERE conversation_id=$1 AND sender_id<>$2 AND deleted_at IS NULL
			ON CONFLICT(message_id,user_id) DO UPDATE
			SET delivered_at=COALESCE(message_receipts.delivered_at,EXCLUDED.delivered_at),
			    read_at=COALESCE(message_receipts.read_at,EXCLUDED.read_at)`,
			conversationID, u.ID)
		if err != nil {
			writeAuthJSON(w, http.StatusInternalServerError, map[string]string{"error":"could not update read receipts"})
			return
		}
		writeAuthJSON(w, http.StatusOK, map[string]bool{"ok":true})
	})

	// Only a conversation member can inspect receipts for one of its messages.
	mux.HandleFunc("/api/messages/{id}/receipts", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireAccount(w, r)
		if !ok { return }
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error":"invalid message id"})
			return
		}
		var member bool
		err = a.db.QueryRow(`SELECT EXISTS(
			SELECT 1 FROM messages m JOIN conversation_members cm ON cm.conversation_id=m.conversation_id
			WHERE m.id=$1 AND cm.user_id=$2)`, id, u.ID).Scan(&member)
		if err != nil || !member {
			writeAuthJSON(w, http.StatusNotFound, map[string]string{"error":"message not found"})
			return
		}
		rows, err := a.db.Query(`SELECT u.username, r.delivered_at, r.read_at
			FROM message_receipts r JOIN users u ON u.id=r.user_id
			WHERE r.message_id=$1 ORDER BY u.username`, id)
		if err != nil {
			writeAuthJSON(w, http.StatusInternalServerError, map[string]string{"error":"could not load receipts"})
			return
		}
		defer rows.Close()
		type receipt struct {
			Username string `json:"username"`
			DeliveredAt *time.Time `json:"delivered_at"`
			ReadAt *time.Time `json:"read_at"`
		}
		out := []receipt{}
		for rows.Next() {
			var item receipt
			if rows.Scan(&item.Username, &item.DeliveredAt, &item.ReadAt) == nil { out = append(out, item) }
		}
		writeAuthJSON(w, http.StatusOK, out)
	})
}
