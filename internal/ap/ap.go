// Package ap implements ApiaryPost account mode: local accounts, per-account
// mailboxes, tokens, sessions, local delivery, threads, audit and rate limits.
package ap

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/C01-JNU/apiarypost/config"
	"github.com/C01-JNU/apiarypost/internal/logger"
	"github.com/C01-JNU/apiarypost/internal/shortuuid"
	"golang.org/x/crypto/bcrypt"

	_ "modernc.org/sqlite"
)

// Roles understood by account mode.
const (
	RoleAdmin = "admin"
	RoleUser  = "user"
	RoleAgent = "agent"
)

// Errors mapped to HTTP status codes by the API layer.
var (
	ErrNotFound     = errors.New("not found")
	ErrForbidden    = errors.New("forbidden")
	ErrConflict     = errors.New("conflict")
	ErrUnauthorized = errors.New("unauthorized")
	ErrInvalid      = errors.New("invalid")
	ErrTooMany      = errors.New("too many requests")
)

// Account is an ApiaryPost identity.
type Account struct {
	ID          int64  `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	Disabled    bool   `json:"-"`
}

// Token is a stored API token (the plaintext is only returned once).
type Token struct {
	ID         int64  `json:"id"`
	AccountID  int64  `json:"account_id"`
	Name       string `json:"name"`
	Prefix     string `json:"prefix"`
	Scopes     string `json:"scopes"`
	CreatedAt  string `json:"created_at"`
	LastUsedAt string `json:"last_used_at,omitempty"`
	ExpiresAt  string `json:"expires_at,omitempty"`
	RevokedAt  string `json:"revoked_at,omitempty"`
}

// AuditEntry is one append-only audit record.
type AuditEntry struct {
	ID     int64  `json:"id"`
	TS     string `json:"ts"`
	Actor  string `json:"actor"`
	Action string `json:"action"`
	Detail string `json:"detail"`
}

// Store owns the account-mode SQLite database.
type Store struct {
	db     *sql.DB
	path   string
	sendMu sync.Mutex

	rateMu  sync.Mutex
	buckets map[int64]*bucket

	loginMu    sync.Mutex
	loginFails map[string][]time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

var defaultStore *Store

// Init opens the account-mode database selected by config and ensures a
// bootstrap admin exists. It is called from cmd/root.go before server.Listen.
func Init() error {
	path := config.APDatabase
	if path == "" {
		var err error
		path, err = defaultDatabasePath()
		if err != nil {
			return fmt.Errorf("ap: locate executable for the default database: %w", err)
		}
	}

	s, err := Open(path)
	if err != nil {
		return fmt.Errorf("ap: open database %q (use --ap-database to choose a writable path): %w", path, err)
	}
	email := config.APAdminEmail
	if email == "" {
		email = "admin@apiarypost.local"
	}
	password := config.APAdminPassword
	if password == "" {
		password = os.Getenv("AP_ADMIN_PASSWORD")
	}
	if err := s.EnsureAdmin(email, password); err != nil {
		_ = s.Close()
		return err
	}
	defaultStore = s
	return nil
}

// defaultDatabasePath keeps a release self-contained: the default database is
// written next to the executable, not in the OS configuration or temp directory.
func defaultDatabasePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(exe), "apiarypost.db"), nil
}

// DB returns the process-wide store, or nil when account mode is not enabled.
func DB() *Store { return defaultStore }

// Close closes the process-wide store.
func Close() {
	if defaultStore != nil {
		_ = defaultStore.Close()
		defaultStore = nil
	}
}

// Open opens (and migrates) an account-mode database at path.
func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("ap: empty database path")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("ap: create data dir: %w", err)
	}
	dsn := path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=temp_store(MEMORY)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("ap: open database: %w", err)
	}
	// SQLite allows one writer. Serialising connections keeps transactions and
	// concurrent idempotent sends deterministic; a few agents do not need more.
	db.SetMaxOpenConns(1)
	s := &Store{db: db, path: path, buckets: make(map[int64]*bucket), loginFails: make(map[string][]time.Time)}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the store.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// Path returns the database path (tests and diagnostics).
func (s *Store) Path() string { return s.path }

// Ping checks that the mailbox database is ready to serve requests.
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS ap_accounts (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			email TEXT NOT NULL UNIQUE,
			display_name TEXT NOT NULL DEFAULT '',
			role TEXT NOT NULL DEFAULT 'agent',
			password_hash TEXT NOT NULL DEFAULT '',
			disabled INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS ap_tokens (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			account_id INTEGER NOT NULL REFERENCES ap_accounts(id) ON DELETE CASCADE,
			name TEXT NOT NULL DEFAULT '',
			token_hash TEXT NOT NULL UNIQUE,
			prefix TEXT NOT NULL DEFAULT '',
			scopes TEXT NOT NULL DEFAULT 'read,send',
			created_at TEXT NOT NULL,
			last_used_at TEXT,
			expires_at TEXT,
			revoked_at TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS ap_sessions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			account_id INTEGER NOT NULL REFERENCES ap_accounts(id) ON DELETE CASCADE,
			token_hash TEXT NOT NULL UNIQUE,
			csrf TEXT NOT NULL,
			created_at TEXT NOT NULL,
			expires_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS ap_messages (
			id TEXT PRIMARY KEY,
			message_id TEXT NOT NULL UNIQUE,
			thread_id TEXT NOT NULL,
			from_addr TEXT NOT NULL,
			from_name TEXT NOT NULL DEFAULT '',
			to_hdr TEXT NOT NULL DEFAULT '',
			cc_hdr TEXT NOT NULL DEFAULT '',
			subject TEXT NOT NULL DEFAULT '',
			raw BLOB NOT NULL,
			text_body TEXT NOT NULL DEFAULT '',
			html_body TEXT NOT NULL DEFAULT '',
			references_hdr TEXT NOT NULL DEFAULT '',
			in_reply_to TEXT NOT NULL DEFAULT '',
			search_text TEXT NOT NULL DEFAULT '',
			size INTEGER NOT NULL DEFAULT 0,
			attach_count INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS ap_recipients (
			msg_id TEXT NOT NULL REFERENCES ap_messages(id) ON DELETE CASCADE,
			account_id INTEGER NOT NULL REFERENCES ap_accounts(id) ON DELETE CASCADE,
			kind TEXT NOT NULL,
			folder TEXT NOT NULL,
			read_at TEXT,
			deleted_at TEXT,
			created_at TEXT NOT NULL,
			PRIMARY KEY (msg_id, account_id, kind)
		)`,
		`CREATE TABLE IF NOT EXISTS ap_audit (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ts TEXT NOT NULL,
			actor TEXT NOT NULL,
			action TEXT NOT NULL,
			detail TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS ap_idempotency (
			account_id INTEGER NOT NULL,
			key TEXT NOT NULL,
			request_hash TEXT NOT NULL,
			msg_id TEXT NOT NULL,
			created_at TEXT NOT NULL,
			PRIMARY KEY (account_id, key)
		)`,
		`CREATE INDEX IF NOT EXISTS ap_recipients_account ON ap_recipients(account_id, folder, deleted_at)`,
		`CREATE INDEX IF NOT EXISTS ap_audit_send_sequence ON ap_audit(id, detail) WHERE action = 'message.send'`,
		`CREATE INDEX IF NOT EXISTS ap_messages_thread ON ap_messages(thread_id)`,
		`CREATE INDEX IF NOT EXISTS ap_tokens_hash ON ap_tokens(token_hash)`,
		`CREATE INDEX IF NOT EXISTS ap_sessions_hash ON ap_sessions(token_hash)`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("ap: migrate: %w", err)
		}
	}
	return nil
}

// EnsureAdmin creates the bootstrap admin when no admin exists. An empty
// password generates one and logs it once.
func (s *Store) EnsureAdmin(email, password string) error {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM ap_accounts WHERE role = ?`, RoleAdmin).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	if password == "" {
		password = randomToken("", 16)
		logger.Log().Infof("[ap] bootstrap admin %s password: %s (change it after first login)", email, password)
	}
	_, err := s.CreateAccount(email, "Administrator", RoleAdmin, password)
	return err
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func randomToken(prefix string, n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("ap: crypto/rand failed: " + err.Error())
	}
	return prefix + hex.EncodeToString(b)
}

func normalizeEmail(email string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return "", fmt.Errorf("%w: empty email", ErrInvalid)
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || strings.ToLower(addr.Address) != email {
		return "", fmt.Errorf("%w: invalid email %q", ErrInvalid, email)
	}
	return email, nil
}

// CreateAccount creates an account. admin/user need a password; agent may be
// passwordless and authenticate with a token instead.
func (s *Store) CreateAccount(email, displayName, role, password string) (Account, error) {
	email, err := normalizeEmail(email)
	if err != nil {
		return Account{}, err
	}
	if role != RoleAdmin && role != RoleUser && role != RoleAgent {
		return Account{}, fmt.Errorf("%w: role", ErrInvalid)
	}

	var hash string
	if role != RoleAgent {
		if password == "" {
			return Account{}, fmt.Errorf("%w: password required", ErrInvalid)
		}
		h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return Account{}, err
		}
		hash = string(h)
	}

	res, err := s.db.Exec(
		`INSERT INTO ap_accounts(email, display_name, role, password_hash, created_at) VALUES(?,?,?,?,?)`,
		email, strings.TrimSpace(displayName), role, hash, now(),
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return Account{}, fmt.Errorf("%w: account exists", ErrConflict)
		}
		return Account{}, err
	}
	id, _ := res.LastInsertId()
	a := Account{ID: id, Email: email, DisplayName: displayName, Role: role}
	s.audit("system", "account.create", email)
	return a, nil
}

// ListAccounts returns all accounts.
func (s *Store) ListAccounts() ([]Account, error) {
	rows, err := s.db.Query(`SELECT id, email, display_name, role, disabled FROM ap_accounts ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		var a Account
		var disabled int
		if err := rows.Scan(&a.ID, &a.Email, &a.DisplayName, &a.Role, &disabled); err != nil {
			return nil, err
		}
		a.Disabled = disabled != 0
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetAccountByEmail returns one account.
func (s *Store) GetAccountByEmail(email string) (Account, error) {
	email, err := normalizeEmail(email)
	if err != nil {
		return Account{}, err
	}
	return s.scanAccount(s.db.QueryRow(`SELECT id, email, display_name, role, disabled FROM ap_accounts WHERE email = ?`, email))
}

// GetAccountByID returns one account.
func (s *Store) GetAccountByID(id int64) (Account, error) {
	return s.scanAccount(s.db.QueryRow(`SELECT id, email, display_name, role, disabled FROM ap_accounts WHERE id = ?`, id))
}

func (s *Store) scanAccount(row *sql.Row) (Account, error) {
	var a Account
	var disabled int
	if err := row.Scan(&a.ID, &a.Email, &a.DisplayName, &a.Role, &disabled); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Account{}, ErrNotFound
		}
		return Account{}, err
	}
	a.Disabled = disabled != 0
	return a, nil
}

// DisableAccount disables an account (soft delete).
func (s *Store) DisableAccount(id int64) error {
	res, err := s.db.Exec(`UPDATE ap_accounts SET disabled = 1 WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	s.audit("system", "account.disable", fmt.Sprintf("%d", id))
	return nil
}

// CreateToken creates a token for an account and returns the plaintext once.
func (s *Store) CreateToken(accountID int64, name, scopes string) (string, Token, error) {
	if _, err := s.GetAccountByID(accountID); err != nil {
		return "", Token{}, err
	}
	if strings.TrimSpace(scopes) == "" {
		scopes = "read,send"
	}
	raw := randomToken("ap_", 24)
	t := Token{
		AccountID: accountID,
		Name:      strings.TrimSpace(name),
		Prefix:    raw[:11],
		Scopes:    scopes,
		CreatedAt: now(),
	}
	res, err := s.db.Exec(
		`INSERT INTO ap_tokens(account_id, name, token_hash, prefix, scopes, created_at) VALUES(?,?,?,?,?,?)`,
		accountID, t.Name, hashToken(raw), t.Prefix, t.Scopes, t.CreatedAt,
	)
	if err != nil {
		return "", Token{}, err
	}
	t.ID, _ = res.LastInsertId()
	s.audit("system", "token.create", fmt.Sprintf("%s/%s", t.Prefix, t.Name))
	return raw, t, nil
}

// ListTokens returns token metadata for an account (never the plaintext).
func (s *Store) ListTokens(accountID int64) ([]Token, error) {
	rows, err := s.db.Query(
		`SELECT id, account_id, name, prefix, scopes, created_at,
		        COALESCE(last_used_at,''), COALESCE(expires_at,''), COALESCE(revoked_at,'')
		 FROM ap_tokens WHERE account_id = ? ORDER BY id`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Token
	for rows.Next() {
		var t Token
		if err := rows.Scan(&t.ID, &t.AccountID, &t.Name, &t.Prefix, &t.Scopes, &t.CreatedAt, &t.LastUsedAt, &t.ExpiresAt, &t.RevokedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RevokeToken revokes a token.
func (s *Store) RevokeToken(id int64) error {
	res, err := s.db.Exec(`UPDATE ap_tokens SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, now(), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	s.audit("system", "token.revoke", fmt.Sprintf("%d", id))
	return nil
}

// AuthenticateToken validates a bearer token and returns the account + scopes.
func (s *Store) AuthenticateToken(raw string) (Account, string, error) {
	if !strings.HasPrefix(raw, "ap_") {
		return Account{}, "", ErrUnauthorized
	}
	var a Account
	var scopes string
	var revoked, expires sql.NullString
	var disabled int
	err := s.db.QueryRow(
		`SELECT a.id, a.email, a.display_name, a.role, a.disabled, t.scopes, t.revoked_at, t.expires_at
		 FROM ap_tokens t JOIN ap_accounts a ON a.id = t.account_id
		 WHERE t.token_hash = ?`, hashToken(raw),
	).Scan(&a.ID, &a.Email, &a.DisplayName, &a.Role, &disabled, &scopes, &revoked, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, "", ErrUnauthorized
	}
	if err != nil {
		return Account{}, "", err
	}
	if disabled != 0 || revoked.Valid {
		return Account{}, "", ErrUnauthorized
	}
	if expires.Valid && expires.String < now() {
		return Account{}, "", ErrUnauthorized
	}
	_, _ = s.db.Exec(`UPDATE ap_tokens SET last_used_at = ? WHERE token_hash = ?`, now(), hashToken(raw))
	a.Disabled = disabled != 0
	return a, scopes, nil
}

// Login checks a password and creates a browser session.
func (s *Store) Login(email, password string) (string, string, Account, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if !s.allowLogin(email) {
		return "", "", Account{}, ErrTooMany
	}
	a, err := s.GetAccountByEmail(email)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return "", "", Account{}, ErrUnauthorized
		}
		return "", "", Account{}, err
	}
	if a.Disabled {
		return "", "", Account{}, ErrForbidden
	}
	var hash string
	if err := s.db.QueryRow(`SELECT password_hash FROM ap_accounts WHERE id = ?`, a.ID).Scan(&hash); err != nil {
		return "", "", Account{}, err
	}
	if hash == "" || bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		s.recordLoginFail(email)
		return "", "", Account{}, ErrUnauthorized
	}
	s.clearLoginFails(email)

	raw := randomToken("s_", 24)
	csrf := randomToken("c_", 24)
	expires := time.Now().Add(12 * time.Hour).UTC().Format(time.RFC3339)
	if _, err := s.db.Exec(
		`INSERT INTO ap_sessions(account_id, token_hash, csrf, created_at, expires_at) VALUES(?,?,?,?,?)`,
		a.ID, hashToken(raw), csrf, now(), expires,
	); err != nil {
		return "", "", Account{}, err
	}
	s.audit(a.Email, "session.login", "")
	return raw, csrf, a, nil
}

// AuthenticateSession validates a browser session cookie.
func (s *Store) AuthenticateSession(raw string) (Account, string, error) {
	if !strings.HasPrefix(raw, "s_") {
		return Account{}, "", ErrUnauthorized
	}
	var a Account
	var csrf string
	var expires string
	var disabled int
	err := s.db.QueryRow(
		`SELECT a.id, a.email, a.display_name, a.role, a.disabled, s.csrf, s.expires_at
		 FROM ap_sessions s JOIN ap_accounts a ON a.id = s.account_id
		 WHERE s.token_hash = ?`, hashToken(raw),
	).Scan(&a.ID, &a.Email, &a.DisplayName, &a.Role, &disabled, &csrf, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, "", ErrUnauthorized
	}
	if err != nil {
		return Account{}, "", err
	}
	if disabled != 0 || expires < now() {
		return Account{}, "", ErrUnauthorized
	}
	a.Disabled = disabled != 0
	return a, csrf, nil
}

// Logout removes a session.
func (s *Store) Logout(raw string) {
	_, _ = s.db.Exec(`DELETE FROM ap_sessions WHERE token_hash = ?`, hashToken(raw))
}

// allowLogin limits password attempts to 10 per email per 5 minutes.
func (s *Store) allowLogin(email string) bool {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	cutoff := time.Now().Add(-5 * time.Minute)
	kept := s.loginFails[email][:0]
	for _, t := range s.loginFails[email] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	s.loginFails[email] = kept
	return len(kept) < 10
}

func (s *Store) recordLoginFail(email string) {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	s.loginFails[email] = append(s.loginFails[email], time.Now())
}

func (s *Store) clearLoginFails(email string) {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	delete(s.loginFails, email)
}

// Audit appends an audit row.
func (s *Store) audit(actor, action, detail string) {
	_, _ = s.db.Exec(`INSERT INTO ap_audit(ts, actor, action, detail) VALUES(?,?,?,?)`, now(), actor, action, detail)
}

// AuditEntries returns the newest audit rows.
func (s *Store) AuditEntries(limit int) ([]AuditEntry, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(`SELECT id, ts, actor, action, detail FROM ap_audit ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.TS, &e.Actor, &e.Action, &e.Detail); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// allowSend implements a small token bucket per account.
func (s *Store) allowSend(accountID int64) bool {
	const (
		perMinute = 60.0
		burst     = 20.0
	)
	s.rateMu.Lock()
	defer s.rateMu.Unlock()

	b := s.buckets[accountID]
	if b == nil {
		b = &bucket{tokens: burst, last: time.Now()}
		s.buckets[accountID] = b
	}
	t := time.Now()
	b.tokens += t.Sub(b.last).Minutes() * perMinute
	if b.tokens > burst {
		b.tokens = burst
	}
	b.last = t
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// newID returns a new short row id and RFC Message-ID.
func newID() (string, string) {
	id := shortuuid.New()
	return id, id + "@apiarypost.local"
}
