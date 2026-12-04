package main

import (
    "context"
    "database/sql"
    "encoding/json"
    "log"
    "net/http"
    "os"
    "strings"
    "time"

    webpush "github.com/SherClockHolmes/webpush-go"
)

// sendPushForConversation sends a privacy-preserving notification to each
// other conversation member. Message contents are never included.
func (a *authServer) sendPushForConversation(conversationID, senderID int64, sender string) {
    publicKey := strings.TrimSpace(os.Getenv("VAPID_PUBLIC_KEY"))
    privateKey := strings.TrimSpace(os.Getenv("VAPID_PRIVATE_KEY"))
    subject := strings.TrimSpace(os.Getenv("VAPID_SUBJECT"))
    if publicKey == "" || privateKey == "" || subject == "" || a.db == nil {
        return
    }

    rows, err := a.db.Query(
        "SELECT ps.id, ps.endpoint, ps.p256dh, ps.auth " +
        "FROM push_subscriptions ps " +
        "JOIN conversation_members cm ON cm.user_id=ps.user_id " +
        "WHERE cm.conversation_id=$1 AND cm.user_id<>$2",
        conversationID, senderID,
    )
    if err != nil {
        log.Printf("push subscriptions query: %v", err)
        return
    }
    type target struct {
        id int64
        endpoint string
        p256dh string
        auth string
    }
    targets := []target{}
    for rows.Next() {
        var item target
        if err := rows.Scan(&item.id, &item.endpoint, &item.p256dh, &item.auth); err == nil {
            targets = append(targets, item)
        }
    }
    if err := rows.Err(); err != nil {
        log.Printf("push subscription rows: %v", err)
    }
    _ = rows.Close()

    payload, err := json.Marshal(map[string]string{
        "title": "New message",
        "body": "@" + sender + " sent you a message.",
        "url": "/",
        "tag": "conversation-message",
    })
    if err != nil {
        log.Printf("push payload encoding: %v", err)
        return
    }

    for _, item := range targets {
        ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
        subscription := &webpush.Subscription{
            Endpoint: item.endpoint,
            Keys: webpush.Keys{P256dh: item.p256dh, Auth: item.auth},
        }
        response, sendErr := webpush.SendNotificationWithContext(ctx, payload, subscription, &webpush.Options{
            Subscriber: subject,
            VAPIDPublicKey: publicKey,
            VAPIDPrivateKey: privateKey,
            TTL: 60,
            HTTPClient: &http.Client{Timeout: 10*time.Second},
        })
        cancel()
        if sendErr != nil {
            log.Printf("push delivery to subscription %d failed: %v", item.id, sendErr)
            continue
        }
        _ = response.Body.Close()
        if response.StatusCode == http.StatusGone || response.StatusCode == http.StatusNotFound {
            if _, err := a.db.Exec("DELETE FROM push_subscriptions WHERE id=$1", item.id); err != nil && err != sql.ErrNoRows {
                log.Printf("remove expired push subscription %d: %v", item.id, err)
            }
            continue
        }
        if response.StatusCode < 200 || response.StatusCode >= 300 {
            log.Printf("push service returned status %d for subscription %d", response.StatusCode, item.id)
        }
    }
}
