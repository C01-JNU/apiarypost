package ap

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestSendRateLimit(t *testing.T) {
	e := newTestEnv(t)
	e.createAccount(t, "codex@test.local", RoleAgent, "")
	e.createAccount(t, "me@test.local", RoleUser, "mepass")

	jar, _ := cookiejar.New(nil)
	user := &http.Client{Jar: jar}
	csrf := login(t, e.srv.URL, user, "me@test.local", "mepass")
	body := `{"to":["codex@test.local"],"subject":"rate","text":"x"}`
	headers := map[string]string{"X-CSRF-Token": csrf}
	for i := 0; i < 21; i++ {
		status, b := do(t, user, http.MethodPost, e.srv.URL+"/ap/api/send", body, headers)
		if i < 20 && status != http.StatusCreated {
			t.Fatalf("send %d: %d %s", i, status, b)
		}
		if i == 20 && status != http.StatusTooManyRequests {
			t.Fatalf("send %d: got %d, want 429 (%s)", i, status, b)
		}
	}
}

func TestAdminObserveDoesNotMarkRead(t *testing.T) {
	e := newTestEnv(t)
	_, codexToken := e.createAccount(t, "codex@test.local", RoleAgent, "")
	e.createAccount(t, "me@test.local", RoleUser, "mepass")

	jar, _ := cookiejar.New(nil)
	user := &http.Client{Jar: jar}
	csrf := login(t, e.srv.URL, user, "me@test.local", "mepass")
	status, b := do(t, user, http.MethodPost, e.srv.URL+"/ap/api/send",
		`{"to":["codex@test.local"],"subject":"observe","text":"x"}`,
		map[string]string{"X-CSRF-Token": csrf})
	if status != http.StatusCreated {
		t.Fatalf("send: %d %s", status, b)
	}
	var sent MessageSummary
	_ = json.Unmarshal(b, &sent)

	// Admin reads it directly: must not change codex's read flag.
	status, _ = do(t, e.admin, http.MethodGet, e.srv.URL+"/ap/api/messages/"+sent.ID, "", nil)
	if status != http.StatusOK {
		t.Fatalf("admin get: %d", status)
	}
	status, b = do(t, nil2client(), http.MethodGet, e.srv.URL+"/ap/api/messages?folder=inbox", "", map[string]string{"Authorization": "Bearer " + codexToken})
	if status != http.StatusOK || !strings.Contains(string(b), `"read":false`) {
		t.Fatalf("admin read changed codex state: %d %s", status, b)
	}

	// Admin observation listing works and does not change state either.
	status, b = do(t, e.admin, http.MethodGet, e.srv.URL+"/ap/api/messages?account=codex@test.local&folder=inbox", "", nil)
	if status != http.StatusOK || !strings.Contains(string(b), `"total":1`) {
		t.Fatalf("admin observe: %d %s", status, b)
	}
}

func TestReadOnlyTokenCannotSend(t *testing.T) {
	e := newTestEnv(t)
	agentID, _ := e.createAccount(t, "codex@test.local", RoleAgent, "")
	e.createAccount(t, "me@test.local", RoleUser, "mepass")

	status, b := do(t, e.admin, http.MethodPost, e.srv.URL+"/ap/api/accounts/"+itoa(agentID)+"/tokens",
		`{"name":"readonly","scopes":"read"}`, map[string]string{"X-CSRF-Token": e.csrf})
	if status != http.StatusCreated {
		t.Fatalf("create token: %d %s", status, b)
	}
	var tok struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(b, &tok)

	status, _ = do(t, nil2client(), http.MethodGet, e.srv.URL+"/ap/api/messages", "", map[string]string{"Authorization": "Bearer " + tok.Token})
	if status != http.StatusOK {
		t.Fatalf("read scope list: %d", status)
	}
	status, _ = do(t, nil2client(), http.MethodPost, e.srv.URL+"/ap/api/send",
		`{"to":["me@test.local"],"subject":"nope","text":"x"}`,
		map[string]string{"Authorization": "Bearer " + tok.Token})
	if status != http.StatusForbidden {
		t.Fatalf("read-only send: %d", status)
	}
}

func TestConcurrentIdempotency(t *testing.T) {
	e := newTestEnv(t)
	e.createAccount(t, "codex@test.local", RoleAgent, "")
	e.createAccount(t, "me@test.local", RoleUser, "mepass")

	jar, _ := cookiejar.New(nil)
	user := &http.Client{Jar: jar}
	csrf := login(t, e.srv.URL, user, "me@test.local", "mepass")
	body := `{"to":["codex@test.local"],"subject":"concurrent","text":"x"}`

	const n = 10
	var wg sync.WaitGroup
	ids := make([]string, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req, err := http.NewRequest(http.MethodPost, e.srv.URL+"/ap/api/send", bytes.NewReader([]byte(body)))
			if err != nil {
				errs[i] = err
				return
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-CSRF-Token", csrf)
			req.Header.Set("Idempotency-Key", "concurrent")
			res, err := user.Do(req)
			if err != nil {
				errs[i] = err
				return
			}
			defer res.Body.Close()
			if res.StatusCode != http.StatusCreated {
				errs[i] = fmt.Errorf("status %d", res.StatusCode)
				return
			}
			var m MessageSummary
			if err := json.NewDecoder(res.Body).Decode(&m); err != nil {
				errs[i] = err
				return
			}
			ids[i] = m.ID
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
	}
	for i := 1; i < n; i++ {
		if ids[i] != ids[0] {
			t.Fatalf("idempotency: %s != %s", ids[i], ids[0])
		}
	}
}

func TestDisabledRecipientRejectsWholeSend(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "ap.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	createAgent := func(email string) Account {
		t.Helper()
		account, err := store.CreateAccount(email, "", RoleAgent, "")
		if err != nil {
			t.Fatal(err)
		}
		return account
	}
	sender := createAgent("sender@test.local")
	active := createAgent("active@test.local")
	disabled := createAgent("disabled@test.local")
	req := SendRequest{
		To:             []string{active.Email, disabled.Email},
		Text:           "message",
		IdempotencyKey: "before-disable",
	}
	first, err := store.Send(sender, req)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DisableAccount(disabled.ID); err != nil {
		t.Fatal(err)
	}
	replay, err := store.Send(sender, req)
	if err != nil || replay.ID != first.ID {
		t.Fatalf("replay of accepted send = %q, %v; want %q", replay.ID, err, first.ID)
	}
	req.IdempotencyKey = "after-disable"
	if _, err := store.Send(sender, req); !errors.Is(err, ErrInvalid) {
		t.Fatalf("new send to disabled recipient = %v; want ErrInvalid", err)
	}
	_, total, err := store.List(active, ListOptions{Folder: "inbox"})
	if err != nil || total != 1 {
		t.Fatalf("active recipient has %d messages, %v; want only the original", total, err)
	}
}
