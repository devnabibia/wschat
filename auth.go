package main

import (
 "crypto/hmac"
 "crypto/rand"
 "crypto/sha256"
 "crypto/subtle"
 "database/sql"
 "encoding/base64"
 "encoding/json"
 "fmt"
 "net/http"
 "strings"
 "time"
)

const sessionCookie = "wschat_session"
const passwordIterations = 310000

type authServer struct { db *sql.DB }
type authAccount struct { ID int64 `json:"id"`; Username string `json:"username"` }

func (a *authServer) migrate() error {
 _, err := a.db.Exec("CREATE TABLE IF NOT EXISTS users (id BIGSERIAL PRIMARY KEY, username TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()); CREATE TABLE IF NOT EXISTS sessions (token_hash TEXT PRIMARY KEY, user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE, expires_at TIMESTAMPTZ NOT NULL); CREATE INDEX IF NOT EXISTS sessions_user_idx ON sessions(user_id)")
 return err
}

func derivePassword(password string, salt []byte) []byte {
 mac := hmac.New(sha256.New, []byte(password)); mac.Write(salt); mac.Write([]byte{0,0,0,1})
 u := mac.Sum(nil); out := append([]byte(nil), u...)
 for i := 1; i < passwordIterations; i++ { mac = hmac.New(sha256.New, []byte(password)); mac.Write(u); u = mac.Sum(nil); for j := range out { out[j] ^= u[j] } }
 return out
}
func makePassword(password string) (string,error) {
 if len(password)<10 || len(password)>128 { return "",fmt.Errorf("password must be 10-128 characters") }
 salt:=make([]byte,16); if _,err:=rand.Read(salt);err!=nil{return "",err}
 hash:=derivePassword(password,salt)
 return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s",passwordIterations,base64.RawStdEncoding.EncodeToString(salt),base64.RawStdEncoding.EncodeToString(hash)),nil
}
func verifyPassword(password,record string) bool {
 p:=strings.Split(record,"$"); if len(p)!=4 || p[0]!="pbkdf2-sha256" || p[1]!="310000" { return false }
 salt,e:=base64.RawStdEncoding.DecodeString(p[2]); want,f:=base64.RawStdEncoding.DecodeString(p[3]); if e!=nil||f!=nil||len(want)!=32{return false}
 return subtle.ConstantTimeCompare(derivePassword(password,salt),want)==1
}
func tokenDigest(token string) string { h:=sha256.Sum256([]byte(token)); return base64.RawURLEncoding.EncodeToString(h[:]) }
func (a *authServer) issueSession(w http.ResponseWriter,id int64) error {
 b:=make([]byte,32); if _,err:=rand.Read(b);err!=nil{return err}; token:=base64.RawURLEncoding.EncodeToString(b)
 if _,err:=a.db.Exec("INSERT INTO sessions(token_hash,user_id,expires_at) VALUES($1,$2,$3)",tokenDigest(token),id,time.Now().Add(30*24*time.Hour));err!=nil{return err}
 http.SetCookie(w,&http.Cookie{Name:sessionCookie,Value:token,Path:"/",HttpOnly:true,Secure:true,SameSite:http.SameSiteLaxMode,MaxAge:2592000}); return nil
}
func (a *authServer) currentAccount(r *http.Request)(authAccount,error) {
 c,err:=r.Cookie(sessionCookie); if err!=nil{return authAccount{},err}; var u authAccount
 err=a.db.QueryRow("SELECT u.id,u.username FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=$1 AND s.expires_at>NOW()",tokenDigest(c.Value)).Scan(&u.ID,&u.Username)
 return u,err
}
func writeAuthJSON(w http.ResponseWriter,status int,v any){w.Header().Set("Content-Type","application/json");w.WriteHeader(status);_ = json.NewEncoder(w).Encode(v)}
func (a *authServer) routes(mux *http.ServeMux) {
 mux.HandleFunc("/api/register",func(w http.ResponseWriter,r *http.Request){
  if r.Method!="POST"{http.Error(w,"method not allowed",405);return}
  var in struct{Username string `json:"username"`;Password string `json:"password"`}
  if json.NewDecoder(http.MaxBytesReader(w,r.Body,8192)).Decode(&in)!=nil || !validUser.MatchString(in.Username){writeAuthJSON(w,400,map[string]string{"error":"username must be 2-32 letters, numbers, or underscores"});return}
  record,err:=makePassword(in.Password);if err!=nil{writeAuthJSON(w,400,map[string]string{"error":err.Error()});return}
  var id int64;err=a.db.QueryRow("INSERT INTO users(username,password_hash) VALUES($1,$2) RETURNING id",in.Username,record).Scan(&id)
  if err!=nil{writeAuthJSON(w,409,map[string]string{"error":"username is already taken"});return}
  if a.issueSession(w,id)!=nil{writeAuthJSON(w,500,map[string]string{"error":"could not create session"});return};writeAuthJSON(w,201,authAccount{ID:id,Username:in.Username})
 })
 mux.HandleFunc("/api/login",func(w http.ResponseWriter,r *http.Request){
  if r.Method!="POST"{http.Error(w,"method not allowed",405);return}
  var in struct{Username string `json:"username"`;Password string `json:"password"`}
  if json.NewDecoder(http.MaxBytesReader(w,r.Body,8192)).Decode(&in)!=nil{writeAuthJSON(w,400,map[string]string{"error":"invalid request"});return}
  var u authAccount;var record string;err:=a.db.QueryRow("SELECT id,username,password_hash FROM users WHERE username=$1",in.Username).Scan(&u.ID,&u.Username,&record)
  if err!=nil||!verifyPassword(in.Password,record){writeAuthJSON(w,401,map[string]string{"error":"invalid username or password"});return}
  if a.issueSession(w,u.ID)!=nil{writeAuthJSON(w,500,map[string]string{"error":"could not create session"});return};writeAuthJSON(w,200,u)
 })
 mux.HandleFunc("/api/logout",func(w http.ResponseWriter,r *http.Request){
  if r.Method!="POST"{http.Error(w,"method not allowed",405);return};if c,err:=r.Cookie(sessionCookie);err==nil{_,_=a.db.Exec("DELETE FROM sessions WHERE token_hash=$1",tokenDigest(c.Value))}
  http.SetCookie(w,&http.Cookie{Name:sessionCookie,Value:"",Path:"/",HttpOnly:true,Secure:true,SameSite:http.SameSiteLaxMode,MaxAge:-1});writeAuthJSON(w,200,map[string]bool{"ok":true})
 })
 mux.HandleFunc("/api/me",func(w http.ResponseWriter,r *http.Request){u,err:=a.currentAccount(r);if err!=nil{writeAuthJSON(w,401,map[string]string{"error":"authentication required"});return};writeAuthJSON(w,200,u)})
}
