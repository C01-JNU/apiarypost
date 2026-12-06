package ap

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/C01-JNU/apiarypost/config"
)

type principal struct {
	Account Account
	CSRF    string
	Scopes  string
	Via     string
}

func (p principal) isAdmin() bool { return p.Account.Role == RoleAdmin }

func (p principal) canSend() bool {
	if p.Via != "token" {
		return true
	}
	return hasScope(p.Scopes, "send")
}

func (p principal) canRead() bool {
	if p.Via != "token" {
		return true
	}
	return hasScope(p.Scopes, "read") || hasScope(p.Scopes, "send")
}

func hasScope(scopes, want string) bool {
	for _, s := range strings.Split(scopes, ",") {
		if strings.EqualFold(strings.TrimSpace(s), want) {
			return true
		}
	}
	return false
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	code := "internal"
	switch {
	case errors.Is(err, ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, ErrForbidden):
		status, code = http.StatusForbidden, "forbidden"
	case errors.Is(err, ErrConflict):
		status, code = http.StatusConflict, "conflict"
	case errors.Is(err, ErrUnauthorized):
		status, code = http.StatusUnauthorized, "unauthorized"
	case errors.Is(err, ErrInvalid):
		status, code = http.StatusUnprocessableEntity, "invalid"
	case errors.Is(err, ErrTooMany):
		status, code = http.StatusTooManyRequests, "too_many_requests"
	}
	writeJSON(w, status, map[string]any{"error": code, "message": err.Error()})
}

func readJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("%w: empty body", ErrInvalid)
		}
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return nil
}

func (s *Store) auth(next func(http.ResponseWriter, *http.Request, principal)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
			raw := strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
			a, scopes, err := s.AuthenticateToken(raw)
			if err != nil {
				writeErr(w, ErrUnauthorized)
				return
			}
			next(w, r, principal{Account: a, Scopes: scopes, Via: "token"})
			return
		}

		c, err := r.Cookie("ap_session")
		if err != nil {
			writeErr(w, ErrUnauthorized)
			return
		}
		a, csrf, err := s.AuthenticateSession(c.Value)
		if err != nil {
			writeErr(w, ErrUnauthorized)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if r.Header.Get("X-CSRF-Token") != csrf {
				writeErr(w, fmt.Errorf("%w: csrf token", ErrForbidden))
				return
			}
		}
		next(w, r, principal{Account: a, CSRF: csrf, Via: "session"})
	}
}

// Register mounts account-mode routes on mux under <webroot>/ap/.
func (s *Store) Register(mux *http.ServeMux) {
	base := strings.TrimRight(config.Webroot, "/") + "/ap"
	s.registerAgentAPI(mux, base+"/api/agent/v1")

	mux.HandleFunc("GET "+base+"/{$}", s.handleUI)
	mux.HandleFunc("GET "+base+"/ui/", s.handleUIAssets)

	mux.HandleFunc("POST "+base+"/api/login", s.handleLogin)
	mux.HandleFunc("POST "+base+"/api/logout", s.handleLogout)
	mux.HandleFunc("GET "+base+"/api/me", s.auth(s.handleMe))

	mux.HandleFunc("POST "+base+"/api/send", s.auth(s.handleSend))
	mux.HandleFunc("GET "+base+"/api/messages", s.auth(s.handleList))
	mux.HandleFunc("GET "+base+"/api/messages/{id}", s.auth(s.handleGet))
	mux.HandleFunc("POST "+base+"/api/messages/{id}/read", s.auth(s.handleRead))
	mux.HandleFunc("POST "+base+"/api/messages/{id}/unread", s.auth(s.handleUnread))
	mux.HandleFunc("DELETE "+base+"/api/messages/{id}", s.auth(s.handleDelete))
	mux.HandleFunc("POST "+base+"/api/messages/{id}/restore", s.auth(s.handleRestore))
	mux.HandleFunc("POST "+base+"/api/messages/{id}/reply", s.auth(s.handleReply))
	mux.HandleFunc("GET "+base+"/api/messages/{id}/attachments/{index}", s.auth(s.handleAttachment))
	mux.HandleFunc("GET "+base+"/api/threads/{thread}", s.auth(s.handleThread))

	mux.HandleFunc("GET "+base+"/api/accounts", s.auth(s.handleAccounts))
	mux.HandleFunc("POST "+base+"/api/accounts", s.auth(s.handleCreateAccount))
	mux.HandleFunc("DELETE "+base+"/api/accounts/{id}", s.auth(s.handleDeleteAccount))
	mux.HandleFunc("GET "+base+"/api/accounts/{id}/tokens", s.auth(s.handleAccountTokens))
	mux.HandleFunc("POST "+base+"/api/accounts/{id}/tokens", s.auth(s.handleCreateToken))
	mux.HandleFunc("DELETE "+base+"/api/tokens/{id}", s.auth(s.handleRevokeToken))
	mux.HandleFunc("GET "+base+"/api/audit", s.auth(s.handleAudit))
}

func (s *Store) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	token, csrf, a, err := s.Login(req.Email, req.Password)
	if err != nil {
		writeErr(w, err)
		return
	}
	path := strings.TrimRight(config.Webroot, "/") + "/ap/"
	http.SetCookie(w, &http.Cookie{
		Name:     "ap_session",
		Value:    token,
		Path:     path,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   12 * 3600,
	})
	writeJSON(w, http.StatusOK, map[string]any{"account": a, "csrf": csrf})
}

func (s *Store) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("ap_session"); err == nil {
		s.Logout(c.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "ap_session",
		Value:    "",
		Path:     strings.TrimRight(config.Webroot, "/") + "/ap/",
		HttpOnly: true,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Store) handleMe(w http.ResponseWriter, r *http.Request, p principal) {
	writeJSON(w, http.StatusOK, map[string]any{
		"account": p.Account,
		"csrf":    p.CSRF,
		"scopes":  p.Scopes,
		"via":     p.Via,
	})
}

func (s *Store) handleSend(w http.ResponseWriter, r *http.Request, p principal) {
	if !p.canSend() {
		writeErr(w, ErrForbidden)
		return
	}
	var req SendRequest
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if key := strings.TrimSpace(r.Header.Get("Idempotency-Key")); key != "" && req.IdempotencyKey == "" {
		req.IdempotencyKey = key
	}
	msg, err := s.Send(p.Account, req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, msg)
}

func (s *Store) handleList(w http.ResponseWriter, r *http.Request, p principal) {
	if !p.canRead() {
		writeErr(w, ErrForbidden)
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	msgs, total, err := s.List(p.Account, ListOptions{
		Folder:       q.Get("folder"),
		AccountEmail: q.Get("account"),
		Unread:       q.Get("unread") == "1" || q.Get("unread") == "true",
		Query:        q.Get("q"),
		Limit:        limit,
		Offset:       offset,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	if msgs == nil {
		msgs = []MessageSummary{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": msgs, "total": total})
}

func (s *Store) handleGet(w http.ResponseWriter, r *http.Request, p principal) {
	if !p.canRead() {
		writeErr(w, ErrForbidden)
		return
	}
	msg, err := s.Get(p.Account, r.PathValue("id"), p.Account.Role == RoleAdmin)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, msg)
}

func (s *Store) handleRead(w http.ResponseWriter, r *http.Request, p principal) {
	if !p.canSend() {
		writeErr(w, ErrForbidden)
		return
	}
	if err := s.SetRead(p.Account, r.PathValue("id"), true); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Store) handleUnread(w http.ResponseWriter, r *http.Request, p principal) {
	if !p.canSend() {
		writeErr(w, ErrForbidden)
		return
	}
	if err := s.SetRead(p.Account, r.PathValue("id"), false); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Store) handleDelete(w http.ResponseWriter, r *http.Request, p principal) {
	if !p.canSend() {
		writeErr(w, ErrForbidden)
		return
	}
	purge := r.URL.Query().Get("purge") == "1"
	if err := s.Delete(p.Account, r.PathValue("id"), purge); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Store) handleRestore(w http.ResponseWriter, r *http.Request, p principal) {
	if !p.canSend() {
		writeErr(w, ErrForbidden)
		return
	}
	if err := s.Restore(p.Account, r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Store) handleReply(w http.ResponseWriter, r *http.Request, p principal) {
	if !p.canSend() {
		writeErr(w, ErrForbidden)
		return
	}
	var req SendRequest
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if key := strings.TrimSpace(r.Header.Get("Idempotency-Key")); key != "" && req.IdempotencyKey == "" {
		req.IdempotencyKey = key
	}
	msg, err := s.Reply(p.Account, r.PathValue("id"), req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, msg)
}

func (s *Store) handleThread(w http.ResponseWriter, r *http.Request, p principal) {
	if !p.canRead() {
		writeErr(w, ErrForbidden)
		return
	}
	msgs, err := s.Thread(p.Account, r.PathValue("thread"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if msgs == nil {
		msgs = []MessageSummary{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": msgs})
}

func (s *Store) handleAttachment(w http.ResponseWriter, r *http.Request, p principal) {
	if !p.canRead() {
		writeErr(w, ErrForbidden)
		return
	}
	idx, err := strconv.Atoi(r.PathValue("index"))
	if err != nil {
		writeErr(w, fmt.Errorf("%w: attachment index", ErrInvalid))
		return
	}
	meta, data, err := s.Attachment(p.Account, r.PathValue("id"), idx)
	if err != nil {
		writeErr(w, err)
		return
	}
	name := strings.ReplaceAll(meta.Filename, `"`, "")
	if name == "" {
		name = "attachment"
	}
	w.Header().Set("Content-Type", meta.ContentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

func (s *Store) handleAccounts(w http.ResponseWriter, r *http.Request, p principal) {
	if !p.isAdmin() {
		writeErr(w, ErrForbidden)
		return
	}
	accounts, err := s.ListAccounts()
	if err != nil {
		writeErr(w, err)
		return
	}
	if accounts == nil {
		accounts = []Account{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": accounts})
}

func (s *Store) handleCreateAccount(w http.ResponseWriter, r *http.Request, p principal) {
	if !p.isAdmin() {
		writeErr(w, ErrForbidden)
		return
	}
	var req struct {
		Email       string `json:"email"`
		DisplayName string `json:"display_name"`
		Role        string `json:"role"`
		Password    string `json:"password"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if req.Role == "" {
		req.Role = RoleAgent
	}
	a, err := s.CreateAccount(req.Email, req.DisplayName, req.Role, req.Password)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := map[string]any{"account": a}
	if a.Role == RoleAgent {
		raw, tok, err := s.CreateToken(a.ID, "default", "read,send")
		if err != nil {
			writeErr(w, err)
			return
		}
		out["token"] = raw
		out["token_info"] = tok
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Store) handleDeleteAccount(w http.ResponseWriter, r *http.Request, p principal) {
	if !p.isAdmin() {
		writeErr(w, ErrForbidden)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, fmt.Errorf("%w: account id", ErrInvalid))
		return
	}
	if id == p.Account.ID {
		writeErr(w, fmt.Errorf("%w: cannot disable yourself", ErrInvalid))
		return
	}
	target, err := s.GetAccountByID(id)
	if err != nil {
		writeErr(w, err)
		return
	}
	if target.Role == RoleAdmin {
		var admins int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM ap_accounts WHERE role = ? AND disabled = 0`, RoleAdmin).Scan(&admins); err != nil {
			writeErr(w, err)
			return
		}
		if admins <= 1 {
			writeErr(w, fmt.Errorf("%w: cannot disable the last admin", ErrInvalid))
			return
		}
	}
	if err := s.DisableAccount(id); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Store) handleAccountTokens(w http.ResponseWriter, r *http.Request, p principal) {
	if !p.isAdmin() {
		writeErr(w, ErrForbidden)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, fmt.Errorf("%w: account id", ErrInvalid))
		return
	}
	tokens, err := s.ListTokens(id)
	if err != nil {
		writeErr(w, err)
		return
	}
	if tokens == nil {
		tokens = []Token{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": tokens})
}

func (s *Store) handleCreateToken(w http.ResponseWriter, r *http.Request, p principal) {
	if !p.isAdmin() {
		writeErr(w, ErrForbidden)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, fmt.Errorf("%w: account id", ErrInvalid))
		return
	}
	var req struct {
		Name   string `json:"name"`
		Scopes string `json:"scopes"`
	}
	_ = readJSON(w, r, &req)
	raw, tok, err := s.CreateToken(id, req.Name, req.Scopes)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": raw, "token_info": tok})
}

func (s *Store) handleRevokeToken(w http.ResponseWriter, r *http.Request, p principal) {
	if !p.isAdmin() {
		writeErr(w, ErrForbidden)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, fmt.Errorf("%w: token id", ErrInvalid))
		return
	}
	if err := s.RevokeToken(id); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Store) handleAudit(w http.ResponseWriter, r *http.Request, p principal) {
	if !p.isAdmin() {
		writeErr(w, ErrForbidden)
		return
	}
	entries, err := s.AuditEntries(200)
	if err != nil {
		writeErr(w, err)
		return
	}
	if entries == nil {
		entries = []AuditEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"audit": entries})
}

// cookieName is shared with the UI and tests.
const cookieName = "ap_session"
