# Contributing to ApiaryPost

```bash
go build ./...
go test -race ./...
go vet ./...
```

Use Go 1.26 or newer and format changed Go files with `gofmt`. The browser
assets are embedded from `internal/ap/ui/`.

For API changes, update the relevant [browser API](docs/API.md) or
[Agent API](docs/AGENT-API.md) contract and cover the change with tests.
Keep account isolation and per-token permissions intact. See [AGENTS.md](AGENTS.md)
for repository conventions and attribution.
