package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const maxAttachmentBytes = 25 << 20

var safeBucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

type s3Storage struct {
	endpoint *url.URL
	bucket, accessKey, secretKey, region string
}

type attachmentRecord struct {
	ID int64 `json:"id"`
	ConversationID int64 `json:"conversation_id"`
	Sender string `json:"sender"`
	Filename string `json:"filename"`
	ContentType string `json:"content_type"`
	Size int64 `json:"size"`
	CreatedAt time.Time `json:"created_at"`
}

func (a *authServer) migrateMedia() error {
	_, err := a.db.Exec(`
		CREATE TABLE IF NOT EXISTS attachments (
			id BIGSERIAL PRIMARY KEY,
			conversation_id BIGINT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
			sender_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			object_key TEXT NOT NULL UNIQUE,
			filename TEXT NOT NULL,
			content_type TEXT NOT NULL,
			size_bytes BIGINT NOT NULL CHECK (size_bytes > 0 AND size_bytes <= 26214400),
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE INDEX IF NOT EXISTS attachments_conversation_idx ON attachments(conversation_id, id DESC);
	`)
	return err
}

func loadS3Storage() (*s3Storage, error) {
	endpointText := strings.TrimSpace(os.Getenv("R2_ENDPOINT"))
	bucket := strings.TrimSpace(os.Getenv("R2_BUCKET"))
	access := strings.TrimSpace(os.Getenv("R2_ACCESS_KEY_ID"))
	secret := strings.TrimSpace(os.Getenv("R2_SECRET_ACCESS_KEY"))
	if endpointText == "" || bucket == "" || access == "" || secret == "" {
		return nil, fmt.Errorf("media storage is not configured")
	}
	endpoint, err := url.Parse(endpointText)
	if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return nil, fmt.Errorf("R2_ENDPOINT must be an HTTPS endpoint without query or fragment")
	}
	if !safeBucketName.MatchString(bucket) {
		return nil, fmt.Errorf("R2_BUCKET is invalid")
	}
	region := strings.TrimSpace(os.Getenv("R2_REGION"))
	if region == "" {
		region = "auto"
	}
	return &s3Storage{endpoint: endpoint, bucket: bucket, accessKey: access, secretKey: secret, region: region}, nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, value string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(value))
	return mac.Sum(nil)
}

func (s *s3Storage) signedRequest(method, objectKey, contentType string, body []byte) (*http.Response, error) {
	u := *s.endpoint
	keyPath := path.Join("/", strings.TrimSuffix(u.Path, "/"), s.bucket, objectKey)
	u.Path = keyPath
	u.RawPath = ""
	payloadHash := sha256Hex(body)
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	date := now.Format("20060102")
	host := u.Host
	canonicalHeaders := "host:" + host + "\n" +
		"x-amz-content-sha256:" + payloadHash + "\n" +
		"x-amz-date:" + amzDate + "\n"
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"
	canonicalRequest := method + "\n" + u.EscapedPath() + "\n\n" + canonicalHeaders + "\n" + signedHeaders + "\n" + payloadHash
	scope := date + "/" + s.region + "/s3/aws4_request"
	stringToSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + sha256Hex([]byte(canonicalRequest))
	kDate := hmacSHA256([]byte("AWS4"+s.secretKey), date)
	kRegion := hmacSHA256(kDate, s.region)
	kService := hmacSHA256(kRegion, "s3")
	kSigning := hmacSHA256(kService, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))
	authorization := "AWS4-HMAC-SHA256 Credential=" + s.accessKey + "/" + scope + ", SignedHeaders=" + signedHeaders + ", Signature=" + signature

	req, err := http.NewRequest(method, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	req.Header.Set("Authorization", authorization)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	return client.Do(req)
}

func allowedAttachmentType(contentType string) bool {
	switch contentType {
	case "image/jpeg", "image/png", "image/gif", "image/webp",
		"application/pdf", "application/ogg", "audio/mpeg", "audio/ogg", "audio/webm",
		"video/mp4", "video/webm":
		return true
	default:
		return false
	}
}

func cleanAttachmentName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = path.Base(name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == "/" {
		return "attachment"
	}
	if len(name) > 180 {
		name = name[len(name)-180:]
	}
	return name
}

func (a *authServer) mediaRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/conversations/{id}/attachments", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireAccount(w, r)
		if !ok {
			return
		}
		conversationID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || conversationID < 1 {
			writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid conversation"})
			return
		}
		var member bool
		if err = a.db.QueryRow("SELECT EXISTS(SELECT 1 FROM conversation_members WHERE conversation_id=$1 AND user_id=$2)", conversationID, u.ID).Scan(&member); err != nil || !member {
			writeAuthJSON(w, http.StatusNotFound, map[string]string{"error": "conversation not found"})
			return
		}
		switch r.Method {
		case http.MethodGet:
			rows, err := a.db.Query(`SELECT a.id,a.conversation_id,u.username,a.filename,a.content_type,a.size_bytes,a.created_at
				FROM attachments a JOIN users u ON u.id=a.sender_id
				WHERE a.conversation_id=$1 ORDER BY a.id DESC LIMIT 100`, conversationID)
			if err != nil {
				writeAuthJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load attachments"})
				return
			}
			defer rows.Close()
			items := make([]attachmentRecord, 0)
			for rows.Next() {
				var item attachmentRecord
				if rows.Scan(&item.ID, &item.ConversationID, &item.Sender, &item.Filename, &item.ContentType, &item.Size, &item.CreatedAt) == nil {
					items = append(items, item)
				}
			}
			if rows.Err() != nil {
				writeAuthJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load attachments"})
				return
			}
			writeAuthJSON(w, http.StatusOK, items)
		case http.MethodPost:
			if !a.allowAuthAttempt(w, r, "upload-attachment", 30) {
				return
			}
			storage, err := loadS3Storage()
			if err != nil {
				writeAuthJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "file storage is not configured yet"})
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, maxAttachmentBytes)
			if err := r.ParseMultipartForm(maxAttachmentBytes); err != nil {
				writeAuthJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "file is too large; maximum size is 25 MB"})
				return
			}
			if r.MultipartForm != nil { defer r.MultipartForm.RemoveAll() }
			file, header, err := r.FormFile("file")
			if err != nil {
				writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "choose a file to upload"})
				return
			}
			defer file.Close()
			data, err := io.ReadAll(io.LimitReader(file, maxAttachmentBytes+1))
			if err != nil || len(data) == 0 || len(data) > maxAttachmentBytes {
				writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "file is empty or exceeds the 25 MB limit"})
				return
			}
			contentType := http.DetectContentType(data)
			if comma := strings.IndexByte(contentType, ';'); comma >= 0 {
				contentType = contentType[:comma]
			}
			if !allowedAttachmentType(contentType) {
				writeAuthJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "unsupported file type; upload an image, PDF, audio, or video file"})
				return
			}
			var random [16]byte
			if _, err := rand.Read(random[:]); err != nil {
				writeAuthJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not prepare upload"})
				return
			}
			objectKey := fmt.Sprintf("conversations/%d/%s", conversationID, hex.EncodeToString(random[:]))
			response, err := storage.signedRequest(http.MethodPut, objectKey, contentType, data)
			if err != nil {
				writeAuthJSON(w, http.StatusBadGateway, map[string]string{"error": "could not store file"})
				return
			}
			_ = response.Body.Close()
			if response.StatusCode < 200 || response.StatusCode >= 300 {
				writeAuthJSON(w, http.StatusBadGateway, map[string]string{"error": "storage provider rejected the upload"})
				return
			}
			filename := cleanAttachmentName(header.Filename)
			var item attachmentRecord
			err = a.db.QueryRow(`INSERT INTO attachments(conversation_id,sender_id,object_key,filename,content_type,size_bytes)
				VALUES($1,$2,$3,$4,$5,$6)
				RETURNING id,conversation_id,filename,content_type,size_bytes,created_at`,
				conversationID, u.ID, objectKey, filename, contentType, len(data)).
				Scan(&item.ID, &item.ConversationID, &item.Filename, &item.ContentType, &item.Size, &item.CreatedAt)
			item.Sender = u.Username
			if err != nil {
				cleanup, cleanupErr := storage.signedRequest(http.MethodDelete, objectKey, "", nil)
				if cleanupErr == nil {
					_ = cleanup.Body.Close()
				}
				writeAuthJSON(w, http.StatusInternalServerError, map[string]string{"error": "file stored but its record could not be saved"})
				return
			}
			writeAuthJSON(w, http.StatusCreated, item)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	mux.HandleFunc("/api/attachments/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		u, ok := a.requireAccount(w, r)
		if !ok {
			return
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			http.NotFound(w, r)
			return
		}
		var objectKey, filename, contentType string
		var size int64
		err = a.db.QueryRow(`SELECT a.object_key,a.filename,a.content_type,a.size_bytes
			FROM attachments a JOIN conversation_members cm ON cm.conversation_id=a.conversation_id
			WHERE a.id=$1 AND cm.user_id=$2`, id, u.ID).Scan(&objectKey, &filename, &contentType, &size)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		storage, err := loadS3Storage()
		if err != nil {
			writeAuthJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "file storage is not configured"})
			return
		}
		response, err := storage.signedRequest(http.MethodGet, objectKey, "", nil)
		if err != nil {
			writeAuthJSON(w, http.StatusBadGateway, map[string]string{"error": "could not retrieve file"})
			return
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			writeAuthJSON(w, http.StatusBadGateway, map[string]string{"error": "file storage provider could not retrieve the file"})
			return
		}
		disposition := mime.FormatMediaType("attachment", map[string]string{"filename": filename})
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Content-Disposition", disposition)
		w.Header().Set("Content-Length", fmt.Sprintf("%d", size))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, no-store")
		_, _ = io.Copy(w, io.LimitReader(response.Body, size))
	})
}

