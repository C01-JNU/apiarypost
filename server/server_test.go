package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/C01-JNU/apiarypost/config"
	"github.com/C01-JNU/apiarypost/internal/ap"
)

func TestSingleMailboxServer(t *testing.T) {
	store, err := ap.Open(filepath.Join(t.TempDir(), "mailbox.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.EnsureAdmin("admin@example.test", "test-password"); err != nil {
		t.Fatal(err)
	}
	agent, err := store.CreateAccount("agent@example.test", "Agent", ap.RoleAgent, "")
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := store.CreateToken(agent.ID, "client", "read,send")
	if err != nil {
		t.Fatal(err)
	}
	originalRoot := config.Webroot
	t.Cleanup(func() { config.Webroot = originalRoot })
	for _, root := range []string{"/", "/mail/"} {
		t.Run(root, func(t *testing.T) {
			config.Webroot = root
			handler := newHandler(store)
			request := func(method, endpoint, body, bearer string, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
				t.Helper()
				r := httptest.NewRequest(method, root+endpoint, strings.NewReader(body))
				if bearer != "" {
					r.Header.Set("Authorization", "Bearer "+bearer)
				}
				if cookie != nil {
					r.AddCookie(cookie)
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				if w.Code != want {
					t.Fatalf("%s %s: got %d, want %d: %s", method, r.URL.Path, w.Code, want, w.Body.String())
				}
				return w
			}
			if w := request("GET", "", "", "", nil, 307); w.Header().Get("Location") != root+"ap/" {
				t.Fatalf("unexpected home redirect: %s", w.Header().Get("Location"))
			}
			request("GET", "ap/", "", "", nil, 200)
			request("GET", "ap/ui/app.js", "", "", nil, 200)
			request("GET", "readyz", "", "", nil, 200)
			request("GET", "api/v1/messages", "", "", nil, 404)
			request("POST", "api/v1/send", "{}", "", nil, 404)
			request("GET", "dist/app.js", "", "", nil, 404)
			login := request("POST", "ap/api/login", `{"email":"admin@example.test","password":"test-password"}`, "", nil, 200)
			cookies := login.Result().Cookies()
			if len(cookies) != 1 || cookies[0].Path != root+"ap/" {
				t.Fatalf("unexpected login cookies: %+v", cookies)
			}
			request("GET", "ap/api/me", "", "", cookies[0], 200)
			request("GET", "ap/api/agent/v1/me", "", "", cookies[0], 401)
			w := request("GET", "ap/api/agent/v1/me", "", token, nil, 200)
			var identity struct {
				Account ap.Account `json:"account"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &identity); err != nil || identity.Account.Email != agent.Email {
				t.Fatalf("agent identity = %+v, %v", identity, err)
			}
		})
	}
}
