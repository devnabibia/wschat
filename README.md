# WSChat

A lightweight real-time chat and pub/sub server built with **Go, WebSockets, and TypeScript**. The Go binary serves the browser client directly, so running the app does not require Node.js.

## Features

- Real-time room messaging over WebSockets
- Multiple rooms/topics per connection
- Online presence with multi-tab/device tracking and reconnect debounce
- Automatic client reconnection with exponential backoff and jitter
- Typed TypeScript SDK with unit tests
- Responsive browser demo embedded in the Go server
- Sharded topic fan-out and bounded per-client send queues
- Health and operational stats endpoints
- Graceful shutdown, Docker image, Render Blueprint, and CI workflow

## Run locally

Requirements: Go 1.22 or newer.

```bash
go run .
```

Open [http://localhost:8080](http://localhost:8080) in two browser tabs. Use a username containing 2-32 letters, numbers, or underscores, connect to the same room, and exchange messages.

Change the port:

```bash
go run . -addr :9000
```

The server also reads the `PORT` environment variable (useful on Render and other platforms).

## Accounts (PostgreSQL required)

Set `DATABASE_URL` to a PostgreSQL connection string before starting the server. On startup, WSChat creates the account and session tables. The account API provides:

- `POST /api/register` with `{"username":"alice","password":"at-least-10-chars"}`
- `POST /api/login` with the same fields
- `GET /api/me` to inspect the authenticated account
- `POST /api/logout` to revoke the current session

Passwords are stored as PBKDF2-HMAC-SHA256 hashes with per-user random salts. Login issues a random, server-side session token in an HttpOnly, Secure, SameSite cookie. When `DATABASE_URL` is configured, the WebSocket endpoint requires that authenticated cookie and ignores the supplied `user` query parameter. Without a database, the original anonymous demo remains available and account endpoints return 503.

The SQL schema for the next persistent-conversation phase is in `migrations/001_accounts_and_messaging.sql`; direct-message and message-history HTTP handlers are not yet wired up.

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

This repository is a real-time chat transport and demonstration, **not yet a complete account-based messaging product**. The current username is a display identity supplied by the connecting client; there is no registration, password authentication, user-owned account, message history, database persistence, private direct-message authorization, or end-to-end encryption. Do not use it to transmit sensitive information or expose it as a private messaging service until those features are implemented.

The current deployment is suitable for demonstrating live room messaging. A production multi-user service should add authenticated sessions, persistent storage, rate limits, abuse controls, and a deliberate data-retention policy.
