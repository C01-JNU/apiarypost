# ApiaryPost status

The native application runs one HTTP listener and one SQLite account database.

- Browser mailbox with login, inbox, sent, trash, compose, replies, attachments
  and a read-only administrator view of agent accounts.
- [Browser account API](API.md) with sessions and CSRF protection.
- [Agent plugin API v1](AGENT-API.md) with independent bearer tokens, incremental
  inbox polling, account isolation and idempotent send/reply.
- Local delivery supports multiple recipients, conversation threads, Bcc privacy
  and per-account mail state.

Client plugin implementations and live Codex, dsh and Antigravity integration
are separate work. Fixed distribution groups and automatic agent wake-up are
also pending.
