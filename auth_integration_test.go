package main

import (
 "bytes"
 "database/sql"
 "encoding/json"
 "net/http"
 "net/http/cookiejar"
 "net/http/httptest"
 "os"
 "strconv"
 "testing"
)

func TestPrivateMessagingHTTPFlow(t *testing.T) {
 dsn := os.Getenv("TEST_DATABASE_URL")
 if dsn == "" { t.Skip("TEST_DATABASE_URL is not configured") }
 db, err := sql.Open("postgres", dsn)
 if err != nil { t.Fatal(err) }
 defer db.Close()
 if err := db.Ping(); err != nil { t.Fatalf("connect to test database: %v", err) }
 auth := &authServer{db: db}
 if err := auth.migrate(); err != nil { t.Fatalf("migrate: %v", err) }
 if err := auth.migrateFeatures(); err != nil { t.Fatalf("social feature migrate: %v", err) }
 if _, err := db.Exec("TRUNCATE messages, conversation_members, conversations, sessions, users RESTART IDENTITY CASCADE"); err != nil { t.Fatalf("reset test tables: %v", err) }
 mux := http.NewServeMux()
 auth.routes(mux)
 auth.featureRoutes(mux)
 server := httptest.NewServer(mux)
 defer server.Close()

 newClient := func() *http.Client {
  jar, err := cookiejar.New(nil)
  if err != nil { t.Fatal(err) }
  return &http.Client{Jar: jar}
 }
 alice, bob, charlie := newClient(), newClient(), newClient()
 register := func(client *http.Client, username string) {
  t.Helper()
  payload, _ := json.Marshal(map[string]string{"username": username, "password": "a-very-long-test-password"})
  response, err := client.Post(server.URL+"/api/register", "application/json", bytes.NewReader(payload))
  if err != nil { t.Fatalf("register %s: %v", username, err) }
  defer response.Body.Close()
  if response.StatusCode != http.StatusCreated { t.Fatalf("register %s: status %d", username, response.StatusCode) }
 }
 request := func(client *http.Client, method, path string, payload any) (*http.Response, []byte) {
  t.Helper()
  var body *bytes.Reader
  if payload == nil { body = bytes.NewReader(nil) } else { encoded, err := json.Marshal(payload); if err != nil { t.Fatal(err) }; body = bytes.NewReader(encoded) }
  req, err := http.NewRequest(method, server.URL+path, body)
  if err != nil { t.Fatal(err) }
  if payload != nil { req.Header.Set("Content-Type", "application/json") }
  response, err := client.Do(req)
  if err != nil { t.Fatalf("%s %s: %v", method, path, err) }
  defer response.Body.Close()
  var out bytes.Buffer
  if _, err := out.ReadFrom(response.Body); err != nil { t.Fatal(err) }
  return response, out.Bytes()
 }

 register(alice, "alice")
 register(bob, "bob")
 register(charlie, "charlie")

 response, body := request(alice, http.MethodPut, "/api/profile", map[string]string{"display_name":"Alice A","avatar_url":"https://example.com/alice.png"})
 if response.StatusCode != http.StatusOK { t.Fatalf("update profile status: %d body=%s", response.StatusCode, body) }
 response, body = request(alice, http.MethodGet, "/api/profile", nil)
 var profile profileResponse
 if response.StatusCode != http.StatusOK || json.Unmarshal(body, &profile) != nil || profile.DisplayName != "Alice A" || profile.AvatarURL != "https://example.com/alice.png" { t.Fatalf("unexpected profile response: status=%d body=%s", response.StatusCode, body) }

 response, body = request(alice, http.MethodGet, "/api/users?q=bo", nil)
 if response.StatusCode != http.StatusOK { t.Fatalf("user search status: %d body=%s", response.StatusCode, body) }
 var users []authAccount
 if err := json.Unmarshal(body, &users); err != nil { t.Fatal(err) }
 if len(users) != 1 || users[0].Username != "bob" { t.Fatalf("unexpected search results: %#v", users) }

 response, body = request(alice, http.MethodPost, "/api/conversations", map[string]string{"username": "bob"})
 if response.StatusCode != http.StatusCreated { t.Fatalf("create conversation status: %d body=%s", response.StatusCode, body) }
 var conversation struct { ID int64 `json:"id"` }
 if err := json.Unmarshal(body, &conversation); err != nil { t.Fatal(err) }
 if conversation.ID < 1 { t.Fatalf("invalid conversation id: %d", conversation.ID) }

 response, body = request(alice, http.MethodPost, "/api/conversations/"+strconv.FormatInt(conversation.ID, 10)+"/messages", map[string]string{"body": "hello bob"})
 if response.StatusCode != http.StatusCreated { t.Fatalf("send message status: %d body=%s", response.StatusCode, body) }

 response, body = request(bob, http.MethodGet, "/api/notifications", nil)
 var notifications []notificationResponse
 if response.StatusCode != http.StatusOK || json.Unmarshal(body, &notifications) != nil || len(notifications) != 1 || notifications[0].Kind != "message" { t.Fatalf("unexpected message notifications: status=%d body=%s", response.StatusCode, body) }

 response, body = request(bob, http.MethodGet, "/api/conversations", nil)
 if response.StatusCode != http.StatusOK { t.Fatalf("bob conversation list status: %d body=%s", response.StatusCode, body) }
 var conversations []conversationSummary
 if err := json.Unmarshal(body, &conversations); err != nil { t.Fatal(err) }
 if len(conversations) != 1 || conversations[0].LastMessage != "hello bob" { t.Fatalf("unexpected bob conversations: %#v", conversations) }

 path := "/api/conversations/"+strconv.FormatInt(conversation.ID, 10)+"/messages"
 response, body = request(bob, http.MethodGet, path, nil)
 if response.StatusCode != http.StatusOK { t.Fatalf("bob message history status: %d body=%s", response.StatusCode, body) }
 var messages []chatMessage
 if err := json.Unmarshal(body, &messages); err != nil { t.Fatal(err) }
 if len(messages) != 1 || messages[0].Body != "hello bob" || messages[0].Sender != "alice" { t.Fatalf("unexpected message history: %#v", messages) }

 response, body = request(charlie, http.MethodGet, path, nil)
 if response.StatusCode != http.StatusNotFound { t.Fatalf("non-member read status = %d, want 404; body=%s", response.StatusCode, body) }
 response, body = request(charlie, http.MethodPost, path, map[string]string{"body": "intrusion"})
 if response.StatusCode != http.StatusNotFound { t.Fatalf("non-member send status = %d, want 404; body=%s", response.StatusCode, body) }

 response, body = request(alice, http.MethodPost, "/api/groups", map[string]any{"title":"Project Team","usernames":[]string{"bob","charlie"}})
 if response.StatusCode != http.StatusCreated { t.Fatalf("create group status: %d body=%s", response.StatusCode, body) }
 var group struct { ID int64 }
 if json.Unmarshal(body, &group) != nil || group.ID < 1 { t.Fatalf("invalid group response: %s", body) }

 response, body = request(alice, http.MethodGet, "/api/conversations", nil)
 if response.StatusCode != http.StatusOK { t.Fatalf("alice private conversation list status: %d body=%s", response.StatusCode, body) }
 var privateConversations []conversationSummary
 if err := json.Unmarshal(body, &privateConversations); err != nil { t.Fatal(err) }
 if len(privateConversations) != 1 || privateConversations[0].ID != conversation.ID {
  t.Fatalf("group chat leaked into private inbox: %#v", privateConversations)
 }
 groupPath := "/api/conversations/" + strconv.FormatInt(group.ID, 10) + "/messages"
 response, body = request(alice, http.MethodPost, groupPath, map[string]string{"body":"hello team"})
 if response.StatusCode != http.StatusCreated { t.Fatalf("send group message status: %d body=%s", response.StatusCode, body) }
 response, body = request(charlie, http.MethodGet, groupPath, nil)
 if response.StatusCode != http.StatusOK { t.Fatalf("group member history status: %d body=%s", response.StatusCode, body) }

 response, body = request(charlie, http.MethodDelete, "/api/account", map[string]string{"password":"a-very-long-test-password"})
 if response.StatusCode != http.StatusOK { t.Fatalf("delete account status: %d body=%s", response.StatusCode, body) }
 response, body = request(charlie, http.MethodGet, "/api/me", nil)
 if response.StatusCode != http.StatusUnauthorized { t.Fatalf("deleted account session status = %d, want 401; body=%s", response.StatusCode, body) }

}

