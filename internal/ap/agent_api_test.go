package ap

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentAPI(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "agent-api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	create := func(email, role, scopes string) (Account, string) {
		t.Helper()
		account, err := store.CreateAccount(email, "", role, "test-password")
		if err != nil {
			t.Fatal(err)
		}
		token, _, err := store.CreateToken(account.ID, "test", scopes)
		if err != nil {
			t.Fatal(err)
		}
		return account, token
	}
	sender, senderToken := create("codex@test.local", RoleAgent, "read,send")
	receiver, receiverToken := create("antigravity@test.local", RoleAgent, "read,send")
	_, readToken := create("dsh@test.local", RoleAgent, "read")
	_, adminToken := create("admin@test.local", RoleAdmin, "read,send")
	sendOnlyToken, _, err := store.CreateToken(receiver.ID, "send-only", "send")
	if err != nil {
		t.Fatal(err)
	}

	const base = "/ap/api/agent/v1"
	mux := http.NewServeMux()
	store.Register(mux)
	request := func(method, path, token, body, key string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, base+path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	decode := func(b []byte, dst any) {
		t.Helper()
		if err := json.Unmarshal(b, dst); err != nil {
			t.Fatal(err)
		}
	}
	request("GET", "/me", "", "", "", 401)
	request("GET", "/me", adminToken, "", "", 403)
	request("GET", "/messages", sendOnlyToken, "", "", 403)
	request("POST", "/send", readToken, "{}", "", 403)
	request("GET", "/accounts", receiverToken, "", "", 404)

	var me struct {
		Version string  `json:"version"`
		Account Account `json:"account"`
	}
	decode(request("GET", "/me", senderToken, "", "", 200), &me)
	if me.Version != "v1" || me.Account.Email != sender.Email {
		t.Fatalf("unexpected identity: %+v", me)
	}
	send := func(subject string) MessageSummary {
		t.Helper()
		body, err := json.Marshal(SendRequest{To: []string{receiver.Email}, Subject: subject})
		if err != nil {
			t.Fatal(err)
		}
		var msg MessageSummary
		decode(request("POST", "/send", senderToken, string(body), "", 201), &msg)
		return msg
	}
	first, second := send("first"), send("second")
	request("GET", "/messages/"+first.ID, readToken, "", "", 404)
	request("GET", "/inbox/sync?cursor=bad", receiverToken, "", "", 422)
	request("DELETE", "/messages/"+first.ID+"?purge=1", receiverToken, "", "", 422)
	type page struct {
		Messages   []MessageSummary `json:"messages"`
		NextCursor string           `json:"next_cursor"`
		HasMore    bool             `json:"has_more"`
	}
	syncPage := func(token, cursor string, limit string) page {
		t.Helper()
		var p page
		decode(request("GET", "/inbox/sync?cursor="+cursor+"&limit="+limit, token, "", "", 200), &p)
		return p
	}
	p1 := syncPage(receiverToken, "", "1")
	if len(p1.Messages) != 1 || p1.Messages[0].ID != first.ID || !p1.HasMore || p1.NextCursor == "" {
		t.Fatalf("first page: %+v", p1)
	}
	p2 := syncPage(receiverToken, p1.NextCursor, "1")
	if len(p2.Messages) != 1 || p2.Messages[0].ID != second.ID || p2.HasMore {
		t.Fatalf("second page: %+v", p2)
	}
	empty := syncPage(receiverToken, p2.NextCursor, "1")
	if len(empty.Messages) != 0 || empty.Messages == nil || empty.NextCursor != p2.NextCursor || empty.HasMore {
		t.Fatalf("empty page: %+v", empty)
	}
	if p := syncPage(readToken, "", "1"); len(p.Messages) != 0 {
		t.Fatalf("unrelated account saw deliveries: %+v", p)
	}
	third := send("arrived after polling")
	if p := syncPage(receiverToken, empty.NextCursor, "1"); len(p.Messages) != 1 || p.Messages[0].ID != third.ID {
		t.Fatalf("resumed poll: %+v", p)
	}

	replyPath := "/messages/" + first.ID + "/reply"
	var reply, replay MessageSummary
	decode(request("POST", replyPath, receiverToken, `{"text":"reply"}`, "reply-1", 201), &reply)
	decode(request("POST", replyPath, receiverToken, `{"text":"reply"}`, "reply-1", 201), &replay)
	if reply.ID != replay.ID || reply.ThreadID != first.ThreadID {
		t.Fatalf("reply = %+v, replay = %+v", reply, replay)
	}
	request("POST", replyPath, receiverToken, `{"text":"different"}`, "reply-1", 409)
	if p := syncPage(senderToken, "", "1"); len(p.Messages) != 1 || p.Messages[0].ID != reply.ID {
		t.Fatalf("sender inbox should contain only the reply: %+v", p)
	}
}
