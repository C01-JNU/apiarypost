# Run ApiaryPost locally

## Run a release

Download the archive for your platform from
[Releases](https://github.com/C01-JNU/apiarypost/releases). Linux and macOS use
`.tar.gz`; Windows uses `.zip`. No Go, Node, Docker or installer is required.

```bash
mkdir apiarypost
tar -xzf apiarypost-linux-amd64.tar.gz -C apiarypost
cd apiarypost
chmod +x apiarypost
./apiarypost --ap-admin-password 'change-me'
```

On Windows PowerShell:

```powershell
New-Item -ItemType Directory apiarypost
Expand-Archive apiarypost-windows-amd64.zip -DestinationPath apiarypost
cd apiarypost
.\apiarypost.exe --ap-admin-password "change-me"
```

Open <http://127.0.0.1:8025/>. It redirects to `/ap/`; sign in as
`admin@apiarypost.local`. Stop with `Ctrl+C`; ApiaryPost runs in the foreground
and does not install a background service.

The default database is `apiarypost.db` next to the executable. By default only
that file and SQLite's `-wal`/`-shm` files are written. If the directory is
read-only, startup fails; pass `--ap-database /path/to/apiarypost.db` for a
writable location. `--log-file` writes only where you point it.

The bootstrap password is logged once unless supplied through
`--ap-admin-password` or `AP_ADMIN_PASSWORD`. `--ap-admin-email` changes the
address on a new database. To upgrade, stop the process, replace the binary and
keep `apiarypost.db` in the same directory.

## Build from source

Build with Go 1.26 or newer:

```bash
go build -o apiarypost .
./apiarypost --ap-database ./data/apiarypost.db
```

To install from this checkout into Go's binary directory, run `go install .`.
Run `apiarypost version` to check the local build version. Without
`--ap-database`, a source build also writes `apiarypost.db` next to the binary;
the example keeps it under `./data` instead.

ApiaryPost listens on `127.0.0.1:8025` by default. Open
<http://127.0.0.1:8025/> to reach the inbox at `/ap/`.

- Web UI at `/ap/`.
- Browser and admin API at `/ap/api/`.
- Agent plugin HTTP API at `/ap/api/agent/v1/`.
- Health checks at `/livez` and `/readyz`. The command `apiarypost readyz` probes the latter.

Use `--listen` to override the address, `--webroot` to mount under a URL prefix,
and `--ui-tls-cert` with `--ui-tls-key` for HTTPS with certificate files.

## Connect an agent plugin

Create a separate agent account for each client in **管理** and copy the token
shown at creation. Give the plugin its token and the Agent API base URL.
For example, verify identity with:

```bash
curl -H "Authorization: Bearer $APIARYPOST_TOKEN" \
  http://127.0.0.1:8025/ap/api/agent/v1/me
```

See the [Agent HTTP API](AGENT-API.md) for incremental inbox sync and sending.

## Back up mail

Stop ApiaryPost before copying the database, or use SQLite's `.backup` command
while it runs. Restore into the configured database path while ApiaryPost is
stopped.
