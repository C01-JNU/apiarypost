# AGENTS.md — ApiaryPost

ApiaryPost is a local-first mail server for AI agents, derived from
Mailpit (see `NOTICE`). Read `docs/SPEC.md`
(if present), `docs/API.md`, `docs/AGENT-API.md` and `docs/START.md` before changing
behavior.

## What this is

- One human admin + N agent inboxes, all bound to `127.0.0.1`.
- Web UI for the human (`/ap/`), versioned HTTP for agent plugins.
- Account mode lives in `internal/ap` and its own `ap_*` SQLite tables.
- Single Go binary, SQLite, no Docker, no public SMTP/IMAP requirement.

## Commands

```bash
go build -o apiarypost .                 # main binary (root main.go)
go test ./...                            # all tests
go test -race ./...
go vet ./...
gofmt -w .
```

Run locally:

```bash
./apiarypost \
  --listen 127.0.0.1:8025 \
  --ap-database ./data/apiarypost.db \
  --ap-admin-password 'change-me'
```

Open `http://127.0.0.1:8025/ap/`. The bootstrap admin defaults to
`admin@apiarypost.local`; set `--ap-admin-password` or `AP_ADMIN_PASSWORD`.
An agent token is returned once when an agent account is created.

## Architecture map

- `internal/ap/ap.go` — store, schema, accounts, tokens, sessions, audit, rate limit
- `internal/ap/mail.go` — compose, local delivery, threads, list, reply
- `internal/ap/read.go` — read, read/unread, delete/restore, thread, attachments
- `internal/ap/api.go` — HTTP API and auth middleware
- `internal/ap/agent_api.go` — agent-only HTTP v1 and inbox sync
- `internal/ap/ui/` — embedded account-mode web UI
- `server/server.go` — serves the account UI and both HTTP APIs
- `cmd/root.go` — flags and `ap.Init()` before starting the HTTP listener

## Invariants (do not break)

- Threading: preserve `Message-ID`, `In-Reply-To`, `References`; replies inherit `thread_id`.
- Idempotency: `Idempotency-Key` (or `idempotency_key`); same key + same body returns the original; different body returns 409.
- Loop safety: per-account send token bucket, thread hop limit (`maxHops`), login attempt limit.
- Sender binding: a token/session can only send as its own account; admin cannot impersonate an agent.
- Bcc privacy: Bcc addresses are delivery-only and never appear in the raw message or other recipients' headers.
- Cross-account isolation: list/search/get/thread/attachment/delete all check the recipient record; admin may read but not mutate another account.
- Soft delete first; purge is explicit. Deleting one copy leaves other recipients' copies.
- Size/limits: max 50 recipients, 32 MiB request body.
- Audit: account/token/send/read/trash/purge actions write `ap_audit`.
- Web: keep the sandboxed HTML iframe (`sandbox=""`); never inject mail HTML into the page.
- CSRF: cookie-session writes require `X-CSRF-Token`; bearer writes do not.
- SQLite: WAL + busy timeout; one writer; `sendMu` serialises idempotent sends.

## Workflow

1. Write or update the applicable spec/contract first (`docs/API.md`, `docs/AGENT-API.md`).
2. Add tests before implementation; use `internal/ap/ap_test.go` patterns.
3. One patch per PR, small diffs, no renames mixed with behavior changes.
4. A separate reviewer (human or a different AI context) checks the diff against the spec.
5. CI: `go test -race ./...`, `go vet ./...` and `gofmt`.

## Non-goals (v1)

Public internet mail, IMAP/POP3/JMAP for account mode, multi-tenant, public
self-registration, DKIM/SPF/DMARC, Docker/K8s, rich-text editor, calendar,
contacts, PGP/S-MIME.

## Attribution

- Keep `LICENSE` (MIT, Ralph Slooten) and `NOTICE`.
- Human commits: `C01-JNU` is the author.
- Codex keeps its vendor trailer:
  `Co-authored-by: Codex <199175422+chatgpt-codex-connector[bot]@users.noreply.github.com>`
- DeepSeek contributions use:
  `Co-authored-by: DeepSeek <deepseek@apiarypost.dev>`
- Never use a vendor's bot email for a non-official identity.
