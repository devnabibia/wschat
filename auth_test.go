package main

import (
 "net/http/httptest"
 "testing"
)

func TestPasswordHashAndVerify(t *testing.T) {
 password := "correct horse battery staple"
 record, err := makePassword(password)
 if err != nil { t.Fatalf("makePassword: %v", err) }
 if !verifyPassword(password, record) { t.Fatal("valid password did not verify") }
 if verifyPassword("incorrect password", record) { t.Fatal("incorrect password verified") }
 if verifyPassword(password, "not-a-valid-hash") { t.Fatal("malformed hash verified") }
}

func TestMakePasswordLength(t *testing.T) {
 for _, password := range []string{"short", string(make([]byte, 129))} {
  if _, err := makePassword(password); err == nil { t.Fatalf("expected password length error for %d bytes", len(password)) }
 }
}

func TestTokenDigest(t *testing.T) {
 token := "a-session-token"
 if tokenDigest(token) == token || tokenDigest(token) != tokenDigest(token) { t.Fatal("token digest is not stable and one-way encoded") }
}

func TestAuthAttemptLimit(t *testing.T) {
 auth := &authServer{}
 for i := 0; i < 5; i++ {
  req := httptest.NewRequest("POST", "/api/register", nil)
  req.RemoteAddr = "192.0.2.1:1234"
  if !auth.allowAuthAttempt(httptest.NewRecorder(), req, "register", 5) { t.Fatalf("attempt %d was unexpectedly blocked", i+1) }
 }
 req := httptest.NewRequest("POST", "/api/register", nil)
 req.RemoteAddr = "192.0.2.1:1234"
 recorder := httptest.NewRecorder()
 if auth.allowAuthAttempt(recorder, req, "register", 5) { t.Fatal("attempt above the limit was allowed") }
 if recorder.Code != 429 { t.Fatalf("status = %d, want 429", recorder.Code) }
 if recorder.Header().Get("Retry-After") == "" { t.Fatal("Retry-After header was not set") }
 otherIP := httptest.NewRequest("POST", "/api/register", nil)
 otherIP.RemoteAddr = "198.51.100.2:1234"
 if !auth.allowAuthAttempt(httptest.NewRecorder(), otherIP, "register", 5) { t.Fatal("a different IP was unexpectedly blocked") }
}
