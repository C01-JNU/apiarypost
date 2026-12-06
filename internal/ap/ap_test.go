package ap

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/C01-JNU/apiarypost/config"
)

type testEnv struct {
	store *Store
	srv   *httptest.Server
	admin *http.Client
	csrf  string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	old := config.Webroot
	config.Webroot = "/"
	t.Cleanup(func() { config.Webroot = old })

	s, err := Open(filepath.Join(t.TempDir(), "ap.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.EnsureAdmin("admin@test.local", "adminpass"); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	csrf := login(t, srv.URL, admin, "admin@test.local", "adminpass")
	return &testEnv{store: s, srv: srv, admin: admin, csrf: csrf}
}

func do(t *testing.T, c *http.Client, method, url, body string, headers map[string]string) (int, []byte) {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

func login(t *testing.T, base string, c *http.Client, email, password string) string {
	t.Helper()
	body := `{"email":"` + email + `","password":"` + password + `"}`
	status, b := do(t, c, http.MethodPost, base+"/ap/api/login", body, nil)
	if status != http.StatusOK {
		t.Fatalf("login %s: %d %s", email, status, b)
	}
	var out struct {
		CSRF string `json:"csrf"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out.CSRF
}

func (e *testEnv) createAccount(t *testing.T, email, role, password string) (int64, string) {
	t.Helper()
	body := `{"email":"` + email + `","role":"` + role + `","password":"` + password + `"}`
	status, b := do(t, e.admin, http.MethodPost, e.srv.URL+"/ap/api/accounts", body, map[string]string{"X-CSRF-Token": e.csrf})
	if status != http.StatusCreated {
		t.Fatalf("create %s: %d %s", email, status, b)
	}
	var out struct {
		Account Account `json:"account"`
		Token   string  `json:"token"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out.Account.ID, out.Token
}

func TestSendListReplyAndIsolation(t *testing.T) {
	e := newTestEnv(t)
	_, codexToken := e.createAccount(t, "codex@test.local", RoleAgent, "")
	_, antiToken := e.createAccount(t, "anti@test.local", RoleAgent, "")
	e.createAccount(t, "me@test.local", RoleUser, "mepass")

	config.Webroot = "/"
	jar, _ := cookiejar.New(nil)
	user := &http.Client{Jar: jar}
	csrf := login(t, e.srv.URL, user, "me@test.local", "mepass")

	status, b := do(t, user, http.MethodPost, e.srv.URL+"/ap/api/send",
		`{"to":["codex@test.local","anti@test.local"],"bcc":["admin@test.local"],"subject":"task","text":"hello"}`,
		map[string]string{"X-CSRF-Token": csrf})
	if status != http.StatusCreated {
		t.Fatalf("send: %d %s", status, b)
	}
	var sent MessageSummary
	if err := json.Unmarshal(b, &sent); err != nil {
		t.Fatal(err)
	}

	status, b = do(t, nil2client(), http.MethodGet, e.srv.URL+"/ap/api/messages?folder=inbox", "", map[string]string{"Authorization": "Bearer " + codexToken})
	if status != http.StatusOK {
		t.Fatalf("codex list: %d %s", status, b)
	}
	if !strings.Contains(string(b), `"total":1`) {
		t.Fatalf("codex inbox: %s", b)
	}

	// A message to anti only must not be readable by codex.
	status, b = do(t, user, http.MethodPost, e.srv.URL+"/ap/api/send",
		`{"to":["anti@test.local"],"subject":"private","text":"anti only"}`,
		map[string]string{"X-CSRF-Token": csrf})
	if status != http.StatusCreated {
		t.Fatalf("send private: %d %s", status, b)
	}
	var private MessageSummary
	_ = json.Unmarshal(b, &private)
	status, _ = do(t, nil2client(), http.MethodGet, e.srv.URL+"/ap/api/messages/"+private.ID, "", map[string]string{"Authorization": "Bearer " + codexToken})
	if status != http.StatusNotFound {
		t.Fatalf("cross-account get: %d", status)
	}

	// Reply from codex stays in the same thread.
	status, b = do(t, nil2client(), http.MethodPost, e.srv.URL+"/ap/api/messages/"+sent.ID+"/reply",
		`{"text":"pong"}`,
		map[string]string{"Authorization": "Bearer " + codexToken})
	if status != http.StatusCreated {
		t.Fatalf("reply: %d %s", status, b)
	}
	var reply MessageSummary
	_ = json.Unmarshal(b, &reply)
	if reply.ThreadID != sent.ThreadID {
		t.Fatalf("reply thread %q != %q", reply.ThreadID, sent.ThreadID)
	}
	status, b = do(t, user, http.MethodGet, e.srv.URL+"/ap/api/threads/"+sent.ThreadID, "", nil)
	if status != http.StatusOK || !strings.Contains(string(b), `"messages"`) {
		t.Fatalf("thread: %d %s", status, b)
	}

	// Deleting codex's copy leaves anti's copy.
	status, _ = do(t, nil2client(), http.MethodDelete, e.srv.URL+"/ap/api/messages/"+sent.ID, "", map[string]string{"Authorization": "Bearer " + codexToken})
	if status != http.StatusOK {
		t.Fatalf("delete: %d", status)
	}
	status, b = do(t, nil2client(), http.MethodGet, e.srv.URL+"/ap/api/messages?folder=inbox", "", map[string]string{"Authorization": "Bearer " + antiToken})
	if status != http.StatusOK || !strings.Contains(string(b), sent.ID) {
		t.Fatalf("anti lost copy: %d %s", status, b)
	}
}

func TestBccAndAttachment(t *testing.T) {
	e := newTestEnv(t)
	_, codexToken := e.createAccount(t, "codex@test.local", RoleAgent, "")
	e.createAccount(t, "me@test.local", RoleUser, "mepass")

	jar, _ := cookiejar.New(nil)
	user := &http.Client{Jar: jar}
	csrf := login(t, e.srv.URL, user, "me@test.local", "mepass")
	status, b := do(t, user, http.MethodPost, e.srv.URL+"/ap/api/send",
		`{"to":["codex@test.local"],"bcc":["admin@test.local"],"subject":"att","text":"file","attachments":[{"filename":"hello.txt","content_type":"text/plain","content_base64":"aGVsbG8="}]}`,
		map[string]string{"X-CSRF-Token": csrf})
	if status != http.StatusCreated {
		t.Fatalf("send: %d %s", status, b)
	}
	var sent MessageSummary
	_ = json.Unmarshal(b, &sent)

	status, b = do(t, nil2client(), http.MethodGet, e.srv.URL+"/ap/api/messages/"+sent.ID, "", map[string]string{"Authorization": "Bearer " + codexToken})
	if status != http.StatusOK {
		t.Fatalf("get: %d %s", status, b)
	}
	var d MessageDetail
	_ = json.Unmarshal(b, &d)
	if len(d.To) != 1 || d.To[0] != "codex@test.local" {
		t.Fatalf("bcc leaked into To: %v", d.To)
	}
	if len(d.Attachments) != 1 {
		t.Fatalf("attachments: %+v", d.Attachments)
	}
	status, body := do(t, nil2client(), http.MethodGet, e.srv.URL+"/ap/api/messages/"+sent.ID+"/attachments/0", "", map[string]string{"Authorization": "Bearer " + codexToken})
	if status != http.StatusOK || string(body) != "hello" {
		t.Fatalf("attachment: %d %q", status, body)
	}

	// CSRF is required for cookie sessions.
	status, _ = do(t, user, http.MethodPost, e.srv.URL+"/ap/api/send", `{"to":["codex@test.local"],"subject":"x","text":"y"}`, nil)
	if status != http.StatusForbidden {
		t.Fatalf("csrf: %d", status)
	}
}

func TestIdempotencyAndTokenRevocation(t *testing.T) {
	e := newTestEnv(t)
	agentID, codexToken := e.createAccount(t, "codex@test.local", RoleAgent, "")
	e.createAccount(t, "me@test.local", RoleUser, "mepass")

	jar, _ := cookiejar.New(nil)
	user := &http.Client{Jar: jar}
	csrf := login(t, e.srv.URL, user, "me@test.local", "mepass")
	body := `{"to":["codex@test.local"],"subject":"idem","text":"body"}`
	headers := map[string]string{"X-CSRF-Token": csrf, "Idempotency-Key": "k1"}
	status, b1 := do(t, user, http.MethodPost, e.srv.URL+"/ap/api/send", body, headers)
	if status != http.StatusCreated {
		t.Fatalf("send1: %d %s", status, b1)
	}
	status, b2 := do(t, user, http.MethodPost, e.srv.URL+"/ap/api/send", body, headers)
	if status != http.StatusCreated {
		t.Fatalf("send2: %d %s", status, b2)
	}
	var m1, m2 MessageSummary
	_ = json.Unmarshal(b1, &m1)
	_ = json.Unmarshal(b2, &m2)
	if m1.ID != m2.ID {
		t.Fatalf("idempotency: %s != %s", m1.ID, m2.ID)
	}

	status, _ = do(t, user, http.MethodPost, e.srv.URL+"/ap/api/send", `{"to":["codex@test.local"],"subject":"other","text":"body"}`, headers)
	if status != http.StatusConflict {
		t.Fatalf("conflict: %d", status)
	}

	// Revoke the token and expect 401.
	status, b := do(t, e.admin, http.MethodGet, e.srv.URL+"/ap/api/accounts/"+itoa(agentID)+"/tokens", "", nil)
	if status != http.StatusOK {
		t.Fatalf("tokens: %d %s", status, b)
	}
	var tl struct {
		Tokens []Token `json:"tokens"`
	}
	_ = json.Unmarshal(b, &tl)
	if len(tl.Tokens) == 0 {
		t.Fatal("no tokens")
	}
	status, _ = do(t, e.admin, http.MethodDelete, e.srv.URL+"/ap/api/tokens/"+itoa(tl.Tokens[0].ID), "", map[string]string{"X-CSRF-Token": e.csrf})
	if status != http.StatusOK {
		t.Fatalf("revoke: %d", status)
	}
	status, _ = do(t, nil2client(), http.MethodGet, e.srv.URL+"/ap/api/messages", "", map[string]string{"Authorization": "Bearer " + codexToken})
	if status != http.StatusUnauthorized {
		t.Fatalf("revoked token: %d", status)
	}
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

func nil2client() *http.Client { return &http.Client{} }
