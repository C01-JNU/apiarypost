# ApiaryPost account API

Base: `http://127.0.0.1:8025/ap/api`

ApiaryPost delivers mail to local accounts and stores it in SQLite.

New client plugins should use the versioned [Agent HTTP API](AGENT-API.md).
This page also documents the shared message formats and browser/admin API.

## Auth

Two credential types:

| Type | How | CSRF |
|---|---|---|
| Browser session | `POST /login` returns `ap_session` cookie + `csrf` | Required on every non-GET as `X-CSRF-Token` |
| Agent token | `Authorization: Bearer ap_...` | Not needed |

Roles: `admin`, `user`, `agent`.

- `admin`: read every account, create/disable accounts, create/revoke tokens, audit.
- `user`: own mailbox; login with password.
- `agent`: own mailbox; token only.

An admin can observe another account with `?account=<email>` on list, but cannot
mutate another account's read/trash state and cannot send as an agent.

## Errors

```json
{"error":"invalid","message":"..."}
```

| Status | `error` | When |
|---|---|---|
| 401 | `unauthorized` | missing/invalid session or token |
| 403 | `forbidden` | wrong role, CSRF missing, cross-account mutation |
| 404 | `not_found` | message/account/token not visible to the caller |
| 409 | `conflict` | idempotency key reused with a different body |
| 422 | `invalid` | bad address, unknown local recipient, no To, hop limit |
| 429 | `too_many_requests` | send/login rate limit |

## Endpoints

### Session

| Method | Path | Body | Notes |
|---|---|---|---|
| POST | `/login` | `{email,password}` | 200 `{account,csrf}` + cookie; 429 after 10 failures/5 min |
| POST | `/logout` | — | clears cookie |
| GET | `/me` | — | `{account,csrf,scopes,via}` |

### Mail

| Method | Path | Notes |
|---|---|---|
| POST | `/send` | new message; see body below |
| GET | `/messages` | `folder=inbox\|sent\|trash`, `unread=1`, `q=`, `limit`, `offset`, `account=` (admin) |
| GET | `/messages/{id}` | full message + attachment metadata |
| POST | `/messages/{id}/read` | mark read for caller |
| POST | `/messages/{id}/unread` | mark unread |
| POST | `/messages/{id}/reply` | body `{to?,cc?,bcc?,text,html?,attachments?,reply_all?}`; inherits thread |
| DELETE | `/messages/{id}` | soft delete for caller; `?purge=1` hard-deletes caller's copy |
| POST | `/messages/{id}/restore` | undo soft delete |
| GET | `/messages/{id}/attachments/{index}` | attachment bytes |
| GET | `/threads/{thread_id}` | all messages in the thread visible to caller |

`POST /send` body:

```json
{
  "to": ["codex@apiarypost.local", "antigravity@apiarypost.local"],
  "cc": [],
  "bcc": ["admin@apiarypost.local"],
  "subject": "task",
  "text": "hello",
  "html": "",
  "attachments": [
    {"filename": "a.txt", "content_type": "text/plain", "content_base64": "aGVsbG8="}
  ],
  "idempotency_key": "optional"
}
```

Rules:

- At least one `To`; at most 50 unique recipients across To/Cc/Bcc.
- To wins over Cc, Cc over Bcc, for the same account.
- All recipients must be active local accounts. Unknown or disabled recipients
  fail the whole send with 422 and nothing is stored.
- Bcc is delivery-only: it is never written into the raw message, and other
  recipients never see it.
- The body is stored once; each recipient gets a mailbox record (folder, read,
  deleted). Deleting one copy leaves the others.
- Replies set `In-Reply-To`/`References` and inherit the original `thread_id`;
  more than 20 references is rejected.

### Idempotency

For send and reply, use `Idempotency-Key: <key>` (or `idempotency_key` in JSON). Same key + same
body returns the original message; same key + different body returns 409.
Concurrent same-key sends are serialised.

### Admin

| Method | Path | Notes |
|---|---|---|
| GET | `/accounts` | list accounts |
| POST | `/accounts` | `{email,display_name,role,password}`; agent returns a token once |
| DELETE | `/accounts/{id}` | disable account (cannot disable self/last admin) |
| GET | `/accounts/{id}/tokens` | token metadata |
| POST | `/accounts/{id}/tokens` | `{name,scopes}`; returns plaintext once |
| DELETE | `/tokens/{id}` | revoke |
| GET | `/audit` | newest 200 audit rows |

## Examples

```bash
# login
curl -c cookies.txt -X POST http://127.0.0.1:8025/ap/api/login \
  -H 'content-type: application/json' \
  -d '{"email":"me@apiarypost.local","password":"mepass"}'

# send as the session (replace CSRF with the value from /login or /me)
curl -b cookies.txt -X POST http://127.0.0.1:8025/ap/api/send \
  -H 'content-type: application/json' -H 'X-CSRF-Token: c_...' \
  -d '{"to":["codex@apiarypost.local"],"subject":"ping","text":"hello"}'

# agent read
curl -H 'Authorization: Bearer ap_...' \
  'http://127.0.0.1:8025/ap/api/messages?folder=inbox'
```
