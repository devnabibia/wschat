package main

import "testing"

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
