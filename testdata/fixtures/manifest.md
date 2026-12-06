# Mail fixtures

Synthetic messages used by `internal/ap/fixtures_test.go` and for manual SMTP
ingest checks. They are not production data.

| File | Covers |
|---|---|
| `multi_recipient.eml` | two To + one Cc |
| `bcc.eml` | Bcc header privacy |
| `attachment.eml` | multipart/mixed, base64 attachment |
| `reply_chain.eml` | In-Reply-To / References |
| `malicious_html.eml` | script / onerror / javascript: link |
| `long_header.eml` | ~900-char subject |
| `unknown_recipient.eml` | external recipient for rejection tests |
