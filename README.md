# WSChat

A lightweight real-time chat and pub/sub server built with **Go, WebSockets, and TypeScript**. The Go binary serves the browser client directly, so running the app does not require Node.js.

## Features

- Real-time room messaging over WebSockets
- Multiple rooms/topics per connection
- Online presence with multi-tab/device tracking and reconnect debounce
- Automatic client reconnection with exponential backoff and jitter
- Typed TypeScript SDK with unit tests
- Responsive account interface with registration, sign-in, user search, private chats, and message history
- Group conversations with administrator-controlled member invitations
- Editable display names and HTTPS profile-picture URLs
- Authenticated chat attachments stored in Cloudflare R2 or S3-compatible object storage (25 MB limit; images, audio, video, and PDF)
- Persistent in-app notifications and browser notifications while WSChat is open
- Password-confirmed account deletion with cascading personal-data cleanup
- Live private-message delivery over authenticated WebSocket subscriptions
- Sharded topic fan-out and bounded per-client send queues
- Health and operational stats endpoints
- Graceful shutdown, Docker image, Render Blueprint, and CI workflow

## Run locally

Requirements: Go 1.22 or newer.

```bash
go run .
```

Open [http://localhost:8080](http://localhost:8080). Without `DATABASE_URL`, the original anonymous room-chat transport is available for SDK/demo testing, while account registration and private chats are disabled. To use the account-based interface, configure PostgreSQL as described below.

Change the port:

```bash
go run . -addr :9000
```

The server also reads the `PORT` environment variable (useful on Render and other platforms).

## Accounts (PostgreSQL required)

Set `DATABASE_URL` to a PostgreSQL connection string before starting the server. On startup, WSChat creates the account, session, conversation, membership, and message tables. The account API provides:

- `POST /api/register` with `{"username":"alice","password":"at-least-10-chars"}`
- `POST /api/login` with the same fields
- `GET /api/me` to inspect the authenticated account
- `GET /api/profile` and `PUT /api/profile` to read/update display name and HTTPS avatar URL
- `GET /api/groups` and `POST /api/groups` to list/create group conversations; creation accepts `{"title":"Team","usernames":["bob","carol"]}`
- `POST /api/groups/{id}/members` to invite a user (group admins only)
- `GET /api/notifications` and `POST /api/notifications/{id}/read` to retrieve/acknowledge notifications
- `DELETE /api/account` with `{"password":"your-password"}` to permanently delete the signed-in account
- `POST /api/logout` to revoke the current session
- `GET /api/users?q=al` to search usernames (authenticated)
- `GET /api/conversations` to list your private conversations
- `POST /api/conversations` with `{"username":"bob"}` to create or reuse a one-to-one conversation
- `GET /api/conversations/{id}/messages` to load the latest 100 messages
- `POST /api/conversations/{id}/messages` with `{"body":"Hello"}` to save a private message

Passwords are stored as PBKDF2-HMAC-SHA256 hashes with per-user random salts. Login issues a random, server-side session token in an HttpOnly, Secure, SameSite cookie. When `DATABASE_URL` is configured, the WebSocket endpoint requires that authenticated cookie and ignores the supplied `user` query parameter. Without a database, the original anonymous demo remains available and account endpoints return 503.

The server automatically creates the account, session, conversation, membership, message, profile, and notification schema at startup. New messages create persistent notifications for other conversation members. The browser can display notifications while the app is open if the user grants browser permission; background/offline Web Push is not configured in this release. The browser interface uses these APIs for account management, private conversations, and persistent message history. New messages are broadcast over authenticated WebSocket topics (`dm:{id}`); only conversation members may subscribe, read, or send. The browser keeps a low-frequency HTTP sync as a fallback if the live connection drops.

## Persistent media storage

Chat attachments are stored in a private S3-compatible bucket (Cloudflare R2 is recommended). WSChat never writes uploaded media to the Render filesystem. Configure these environment variables on the web service:

- `R2_ENDPOINT`: HTTPS S3 API endpoint, for example `https://<account-id>.r2.cloudflarestorage.com`
- `R2_BUCKET`: private bucket name
- `R2_ACCESS_KEY_ID`: bucket-scoped access key ID
- `R2_SECRET_ACCESS_KEY`: matching secret access key
- `R2_REGION`: optional signing region; defaults to `auto` for Cloudflare R2

Uploads require an authenticated conversation member and are limited to 25 MB. The server inspects file content (not the supplied filename or browser MIME type) and allows JPEG, PNG, GIF, WebP, PDF, MP3, Ogg, WebM audio, MP4, and WebM video. Downloads are streamed through an authenticated endpoint, so bucket objects do not need public access.

- `GET /api/conversations/{id}/attachments`: list the latest 100 attachments in a conversation
- `POST /api/conversations/{id}/attachments`: multipart upload with field name `file`
- `GET /api/attachments/{id}`: download an attachment (conversation membership required)

The migration creates attachment metadata in PostgreSQL. If storage credentials are absent, the upload endpoint returns 503 and does not accept files. Use a private bucket and credentials scoped only to that bucket.

## HTTP endpoints

| Endpoint | Purpose |
| --- | --- |
| `/` | Embedded browser chat |
| `/ws?user=...` | WebSocket connection |
| `/healthz` | Health check |
| `/stats` | Active connection and fan-out counters |
| `localhost:6060/debug/pprof/` | Local-only Go profiling |

The pprof listener is bound to loopback and is not exposed publicly.

## WebSocket protocol

Client messages are JSON:

```json
{"type":"subscribe","topic":"general"}
{"type":"publish","topic":"general","data":"Hello everyone"}
{"type":"unsubscribe","topic":"general"}
{"type":"who"}
```

Server events include `message`, `presence`, `who`, `ok`, and `error`.

Usernames must be 2-32 characters from `A-Z`, `a-z`, `0-9`, and underscore. Topics must be 1-64 characters and start with a letter or number; subsequent characters may also include `.`, `_`, `:`, and `-`. A connection may subscribe to at most 100 topics. WebSocket payloads are limited to 4 KB.

## TypeScript SDK

The SDK source is in `client-ts/`.

```bash
cd client-ts
npm ci
npm test
npm run typecheck
npm run build
npm run build:web
```

Example:

```ts
import { ChatClient } from "wschat-client";

const chat = new ChatClient({
  url: "wss://your-host.example/ws",
  user: "alice",
});

chat.subscribe("general", (message) => {
  console.log(message.from, message.data);
});

chat.onPresence((event) => {
  console.log(event.from, event.data);
});

await chat.connect();
chat.publish("general", "Hello!");
```

## Docker

```bash
docker build -t wschat .
docker run --rm -p 8080:8080 -e PORT=8080 wschat
```

## Deploy to Render

The included `render.yaml` defines a Docker web service with `/healthz` as its health check. Connect this repository to Render and create a Blueprint instance.

## Tests and quality checks

```bash
go test -race ./...
go vet ./...
go build ./...
```

GitHub Actions runs the Go and TypeScript checks on pushes and pull requests.

## Important production limitations

The account interface requires a persistent PostgreSQL database; without `DATABASE_URL`, account routes intentionally return 503. The service does not provide end-to-end encryption. Before public production use, add login throttling, abuse/reporting controls, account recovery, automated database integration tests, and a documented retention/deletion policy. Do not treat server-side TLS or password hashing as end-to-end encryption.
