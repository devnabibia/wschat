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
 "io"
 "net"
 "net/http"
 "strconv"
 "strings"
 "sync"
 "time"
)

const sessionCookie = "wschat_session"
const passwordIterations = 310000

type authServer struct { db *sql.DB; hub *Hub; rateMu sync.Mutex; authAttempts map[string]authRateWindow }
type authRateWindow struct { started time.Time; count int }
type authAccount struct { ID int64 `json:"id"`; Username string `json:"username"` }
type chatMessage struct { ID int64 `json:"id"`; ConversationID int64 `json:"conversation_id"`; SenderID int64 `json:"sender_id"`; Sender string `json:"sender"`; Body string `json:"body"`; CreatedAt time.Time `json:"created_at"` }
type conversationSummary struct { ID int64 `json:"id"`; Username string `json:"username"`; LastMessage string `json:"last_message"`; UpdatedAt time.Time `json:"updated_at"` }

func (a *authServer) migrate() error {
 _, err := a.db.Exec(`CREATE TABLE IF NOT EXISTS users (id BIGSERIAL PRIMARY KEY, username TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW());
 CREATE TABLE IF NOT EXISTS sessions (token_hash TEXT PRIMARY KEY, user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE, expires_at TIMESTAMPTZ NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW());
 CREATE INDEX IF NOT EXISTS sessions_user_idx ON sessions(user_id);
 CREATE TABLE IF NOT EXISTS conversations (id BIGSERIAL PRIMARY KEY, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW());
 CREATE TABLE IF NOT EXISTS conversation_members (conversation_id BIGINT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE, user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE, PRIMARY KEY (conversation_id,user_id));
 CREATE INDEX IF NOT EXISTS conversation_members_user_idx ON conversation_members(user_id);
 CREATE TABLE IF NOT EXISTS messages (id BIGSERIAL PRIMARY KEY, conversation_id BIGINT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE, sender_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE, body TEXT NOT NULL CHECK (char_length(body) BETWEEN 1 AND 4000), created_at TIMESTAMPTZ NOT NULL DEFAULT NOW());
 CREATE INDEX IF NOT EXISTS messages_conversation_idx ON messages(conversation_id,id)`)
 return err
}

func derivePassword(password string, salt []byte) []byte {
 mac := hmac.New(sha256.New, []byte(password)); mac.Write(salt); mac.Write([]byte{0,0,0,1})
 u := mac.Sum(nil); out := append([]byte(nil), u...)
 for i:=1; i<passwordIterations; i++ { mac=hmac.New(sha256.New,[]byte(password)); mac.Write(u); u=mac.Sum(nil); for j:=range out { out[j]^=u[j] } }
 return out
}
func makePassword(password string)(string,error){
 if len(password)<10 || len(password)>128 { return "",fmt.Errorf("password must be 10-128 characters") }
 salt:=make([]byte,16); if _,err:=rand.Read(salt);err!=nil{return "",err}
 return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s",passwordIterations,base64.RawStdEncoding.EncodeToString(salt),base64.RawStdEncoding.EncodeToString(derivePassword(password,salt))),nil
}
func verifyPassword(password,record string)bool{
 p:=strings.Split(record,"$"); if len(p)!=4 || p[0]!="pbkdf2-sha256" || p[1]!="310000"{return false}
 salt,e:=base64.RawStdEncoding.DecodeString(p[2]); want,f:=base64.RawStdEncoding.DecodeString(p[3]); if e!=nil||f!=nil||len(want)!=32{return false}
 return subtle.ConstantTimeCompare(derivePassword(password,salt),want)==1
}
func tokenDigest(token string)string{h:=sha256.Sum256([]byte(token));return base64.RawURLEncoding.EncodeToString(h[:])}
func (a *authServer) issueSession(w http.ResponseWriter,r *http.Request,id int64)error{
 b:=make([]byte,32);if _,err:=rand.Read(b);err!=nil{return err};token:=base64.RawURLEncoding.EncodeToString(b)
 if _,err:=a.db.Exec("INSERT INTO sessions(token_hash,user_id,expires_at) VALUES($1,$2,$3)",tokenDigest(token),id,time.Now().Add(30*24*time.Hour));err!=nil{return err}
 secure:=r.TLS!=nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"),"https")
 http.SetCookie(w,&http.Cookie{Name:sessionCookie,Value:token,Path:"/",HttpOnly:true,Secure:secure,SameSite:http.SameSiteLaxMode,MaxAge:2592000});return nil
}
func (a *authServer) currentAccount(r *http.Request)(authAccount,error){
 c,err:=r.Cookie(sessionCookie);if err!=nil{return authAccount{},err};var u authAccount
 err=a.db.QueryRow("SELECT u.id,u.username FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=$1 AND s.expires_at>NOW()",tokenDigest(c.Value)).Scan(&u.ID,&u.Username);return u,err
}
func writeAuthJSON(w http.ResponseWriter,status int,v any){w.Header().Set("Content-Type","application/json");w.WriteHeader(status);_ = json.NewEncoder(w).Encode(v)}
func decodeJSON(w http.ResponseWriter,r *http.Request,v any)error{r.Body=http.MaxBytesReader(w,r.Body,16*1024);d:=json.NewDecoder(r.Body);if err:=d.Decode(v);err!=nil{return err};var extra any;if err:=d.Decode(&extra);err==io.EOF{return nil};return fmt.Errorf("request must contain one JSON value")}
func (a *authServer) allowAuthAttempt(w http.ResponseWriter, r *http.Request, action string, limit int) bool {
 ip := r.RemoteAddr
 if host, _, err := net.SplitHostPort(ip); err == nil { ip = host }
 if forwarded := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-For"), ",")[0]); forwarded != "" { ip = forwarded }
 key := action + ":" + ip
 now := time.Now()
 a.rateMu.Lock()
 if a.authAttempts == nil { a.authAttempts = make(map[string]authRateWindow) }
 window, ok := a.authAttempts[key]
 if !ok || now.Sub(window.started) >= 15*time.Minute { window = authRateWindow{started: now} }
 if window.count >= limit {
  retry := int((15*time.Minute - now.Sub(window.started)).Seconds())
  a.rateMu.Unlock()
  w.Header().Set("Retry-After", strconv.Itoa(retry+1))
  writeAuthJSON(w, http.StatusTooManyRequests, map[string]string{"error":"too many attempts; try again later"})
  return false
 }
 window.count++
 a.authAttempts[key] = window
 if len(a.authAttempts) > 10000 { for k, v := range a.authAttempts { if now.Sub(v.started) >= 15*time.Minute { delete(a.authAttempts, k) } } }
 a.rateMu.Unlock()
 return true
}
func (a *authServer) requireAccount(w http.ResponseWriter,r *http.Request)(authAccount,bool){u,err:=a.currentAccount(r);if err!=nil{writeAuthJSON(w,401,map[string]string{"error":"authentication required"});return authAccount{},false};return u,true}

func (a *authServer) routes(mux *http.ServeMux){
 mux.HandleFunc("/api/register",func(w http.ResponseWriter,r *http.Request){if r.Method!="POST"{http.Error(w,"method not allowed",405);return};if !a.allowAuthAttempt(w,r,"register",5){return};var in struct{Username string `json:"username"`;Password string `json:"password"`};if decodeJSON(w,r,&in)!=nil||!validUser.MatchString(in.Username){writeAuthJSON(w,400,map[string]string{"error":"username must be 2-32 letters, numbers, or underscores"});return};record,err:=makePassword(in.Password);if err!=nil{writeAuthJSON(w,400,map[string]string{"error":err.Error()});return};var id int64;err=a.db.QueryRow("INSERT INTO users(username,password_hash) VALUES($1,$2) RETURNING id",in.Username,record).Scan(&id);if err!=nil{writeAuthJSON(w,409,map[string]string{"error":"username is already taken"});return};if a.issueSession(w,r,id)!=nil{writeAuthJSON(w,500,map[string]string{"error":"could not create session"});return};writeAuthJSON(w,201,authAccount{ID:id,Username:in.Username})})
 mux.HandleFunc("/api/login",func(w http.ResponseWriter,r *http.Request){if r.Method!="POST"{http.Error(w,"method not allowed",405);return};if !a.allowAuthAttempt(w,r,"login",10){return};var in struct{Username string `json:"username"`;Password string `json:"password"`};if decodeJSON(w,r,&in)!=nil{writeAuthJSON(w,400,map[string]string{"error":"invalid request"});return};var u authAccount;var record string;err:=a.db.QueryRow("SELECT id,username,password_hash FROM users WHERE username=$1",in.Username).Scan(&u.ID,&u.Username,&record);if err!=nil||!verifyPassword(in.Password,record){writeAuthJSON(w,401,map[string]string{"error":"invalid username or password"});return};if a.issueSession(w,r,u.ID)!=nil{writeAuthJSON(w,500,map[string]string{"error":"could not create session"});return};writeAuthJSON(w,200,u)})
 mux.HandleFunc("/api/logout",func(w http.ResponseWriter,r *http.Request){if r.Method!="POST"{http.Error(w,"method not allowed",405);return};if c,err:=r.Cookie(sessionCookie);err==nil{_,_=a.db.Exec("DELETE FROM sessions WHERE token_hash=$1",tokenDigest(c.Value))};http.SetCookie(w,&http.Cookie{Name:sessionCookie,Value:"",Path:"/",HttpOnly:true,Secure:r.TLS!=nil||strings.EqualFold(r.Header.Get("X-Forwarded-Proto"),"https"),SameSite:http.SameSiteLaxMode,MaxAge:-1});writeAuthJSON(w,200,map[string]bool{"ok":true})})
 mux.HandleFunc("/api/me",func(w http.ResponseWriter,r *http.Request){if r.Method!="GET"{http.Error(w,"method not allowed",405);return};u,ok:=a.requireAccount(w,r);if ok{writeAuthJSON(w,200,u)}})
 mux.HandleFunc("/api/users",func(w http.ResponseWriter,r *http.Request){if r.Method!="GET"{http.Error(w,"method not allowed",405);return};u,ok:=a.requireAccount(w,r);if !ok{return};q:=strings.TrimSpace(r.URL.Query().Get("q"));if len(q)<2||len(q)>32{writeAuthJSON(w,200,[]authAccount{});return};rows,err:=a.db.Query("SELECT id,username FROM users WHERE username ILIKE $1 AND id<>$2 ORDER BY username LIMIT 20",q+"%",u.ID);if err!=nil{writeAuthJSON(w,500,map[string]string{"error":"could not search users"});return};defer rows.Close();out:=[]authAccount{};for rows.Next(){var item authAccount;if rows.Scan(&item.ID,&item.Username)==nil{out=append(out,item)}};writeAuthJSON(w,200,out)})
 mux.HandleFunc("/api/conversations",func(w http.ResponseWriter,r *http.Request){u,ok:=a.requireAccount(w,r);if !ok{return};switch r.Method{case "GET":
  rows,err:=a.db.Query(`SELECT c.id,other.username,COALESCE(last.body,''),COALESCE(last.created_at,c.created_at) FROM conversations c JOIN conversation_members mine ON mine.conversation_id=c.id AND mine.user_id=$1 JOIN conversation_members other_member ON other_member.conversation_id=c.id AND other_member.user_id<>$1 JOIN users other ON other.id=other_member.user_id LEFT JOIN LATERAL (SELECT body,created_at FROM messages WHERE conversation_id=c.id ORDER BY id DESC LIMIT 1) last ON TRUE WHERE c.is_group=FALSE ORDER BY COALESCE(last.created_at,c.created_at) DESC`,u.ID);if err!=nil{writeAuthJSON(w,500,map[string]string{"error":"could not load conversations"});return};defer rows.Close();out:=[]conversationSummary{};for rows.Next(){var c conversationSummary;if rows.Scan(&c.ID,&c.Username,&c.LastMessage,&c.UpdatedAt)==nil{out=append(out,c)}};writeAuthJSON(w,200,out)
 case "POST":var in struct{Username string `json:"username"`};if decodeJSON(w,r,&in)!=nil||!validUser.MatchString(in.Username)||in.Username==u.Username{writeAuthJSON(w,400,map[string]string{"error":"provide another valid username"});return};var otherID int64;if err:=a.db.QueryRow("SELECT id FROM users WHERE username=$1",in.Username).Scan(&otherID);err!=nil{writeAuthJSON(w,404,map[string]string{"error":"user not found"});return};tx,err:=a.db.Begin();if err!=nil{writeAuthJSON(w,500,map[string]string{"error":"could not create conversation"});return};defer tx.Rollback();lockID:=u.ID*1000000007+otherID;if otherID<u.ID{lockID=otherID*1000000007+u.ID};if _,err=tx.Exec("SELECT pg_advisory_xact_lock($1)",lockID);err!=nil{writeAuthJSON(w,500,map[string]string{"error":"could not create conversation"});return};var existing int64;err=tx.QueryRow(`SELECT c.id FROM conversations c JOIN conversation_members a ON a.conversation_id=c.id AND a.user_id=$1 JOIN conversation_members b ON b.conversation_id=c.id AND b.user_id=$2 WHERE (SELECT COUNT(*) FROM conversation_members m WHERE m.conversation_id=c.id)=2 LIMIT 1`,u.ID,otherID).Scan(&existing);if err==nil{_ = tx.Commit();writeAuthJSON(w,200,map[string]int64{"id":existing});return};if err!=sql.ErrNoRows{writeAuthJSON(w,500,map[string]string{"error":"could not check existing conversation"});return};var id int64;if err=tx.QueryRow("INSERT INTO conversations DEFAULT VALUES RETURNING id").Scan(&id);err!=nil{writeAuthJSON(w,500,map[string]string{"error":"could not create conversation"});return};if _,err=tx.Exec("INSERT INTO conversation_members(conversation_id,user_id) VALUES($1,$2),($1,$3)",id,u.ID,otherID);err!=nil{writeAuthJSON(w,500,map[string]string{"error":"could not add conversation members"});return};if err=tx.Commit();err!=nil{writeAuthJSON(w,500,map[string]string{"error":"could not save conversation"});return};writeAuthJSON(w,201,map[string]int64{"id":id})
 default:http.Error(w,"method not allowed",405)}})
 mux.HandleFunc("/api/conversations/{id}/messages",func(w http.ResponseWriter,r *http.Request){u,ok:=a.requireAccount(w,r);if !ok{return};id,err:=strconv.ParseInt(r.PathValue("id"),10,64);if err!=nil||id<1{writeAuthJSON(w,400,map[string]string{"error":"invalid conversation id"});return};var member bool;if err=a.db.QueryRow("SELECT EXISTS(SELECT 1 FROM conversation_members WHERE conversation_id=$1 AND user_id=$2)",id,u.ID).Scan(&member);err!=nil||!member{writeAuthJSON(w,404,map[string]string{"error":"conversation not found"});return};switch r.Method{case "GET":rows,err:=a.db.Query("SELECT m.id,m.conversation_id,m.sender_id,sender.username,m.body,m.created_at FROM (SELECT * FROM messages WHERE conversation_id=$1 ORDER BY id DESC LIMIT 100) m JOIN users sender ON sender.id=m.sender_id ORDER BY m.id ASC",id);if err!=nil{writeAuthJSON(w,500,map[string]string{"error":"could not load messages"});return};defer rows.Close();out:=[]chatMessage{};for rows.Next(){var m chatMessage;if rows.Scan(&m.ID,&m.ConversationID,&m.SenderID,&m.Sender,&m.Body,&m.CreatedAt)==nil{out=append(out,m)}};writeAuthJSON(w,200,out)
 case "POST":var in struct{Body string `json:"body"`};if decodeJSON(w,r,&in)!=nil{writeAuthJSON(w,400,map[string]string{"error":"invalid request"});return};in.Body=strings.TrimSpace(in.Body);if len(in.Body)<1||len(in.Body)>4000{writeAuthJSON(w,400,map[string]string{"error":"message must be 1-4000 characters"});return};var m chatMessage;err=a.db.QueryRow("INSERT INTO messages(conversation_id,sender_id,body) VALUES($1,$2,$3) RETURNING id,conversation_id,sender_id,body,created_at",id,u.ID,in.Body).Scan(&m.ID,&m.ConversationID,&m.SenderID,&m.Body,&m.CreatedAt);if err!=nil{writeAuthJSON(w,500,map[string]string{"error":"could not send message"});return};m.Sender=u.Username;if a.hub!=nil{topic:=fmt.Sprintf("dm:%d",id);a.hub.Publish(topic,mustMarshal(Outbound{Type:"message",Topic:topic,From:u.Username,Data:mustMarshal(m.Body),TS:m.CreatedAt.UnixMilli()}))};go a.sendPushForConversation(id,u.ID,u.Username);writeAuthJSON(w,201,m)
 default:http.Error(w,"method not allowed",405)}})
}
