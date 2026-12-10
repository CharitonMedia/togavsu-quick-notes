package quicknotes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// Checks that need no database: who may come in, and which note text is refused. The
// database half runs on the real core in acceptance/.

// fakeCore answers the context-token check: token "staff-token" is a staff member and
// "client-token" a client sign-in. Anything else is refused.
func fakeCore(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer module-token" || r.URL.Path != "/api/v1/modules/"+ID+"/context-tokens/verify" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		roles := map[string]string{"staff-token": "staff", "client-token": "client"}[r.Header.Get("X-Togavsu-Context-Token")]
		if roles == "" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"viewer_user_id": "u-" + roles, "roles": []string{roles}})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestWhoMayComeIn(t *testing.T) {
	h := New(Config{Core: fakeCore(t).URL, Token: "module-token"}).Handler()
	for _, tc := range []struct {
		method, path, token string
		want                int
	}{
		{"GET", "/widget", "", http.StatusUnauthorized},
		{"GET", "/widget", "forged", http.StatusUnauthorized},
		{"GET", "/notes", "client-token", http.StatusNotFound},
		{"GET", "/api/notes", "client-token", http.StatusNotFound},
		{"POST", "/api/notes", "", http.StatusUnauthorized},
		{"DELETE", "/api/notes/abc", "forged", http.StatusUnauthorized},
	} {
		req := httptest.NewRequest(tc.method, tc.path+"?"+url.Values{"context": {tc.token}}.Encode(), nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s %s as %q = %d, want %d", tc.method, tc.path, tc.token, rec.Code, tc.want)
		}
	}
}

// Empty and too-long notes are refused before anything is saved. A form goes back to
// its page with the message; an agent gets JSON.
func TestNoteText(t *testing.T) {
	h := New(Config{Core: fakeCore(t).URL, Token: "module-token"}).Handler()
	long := strings.Repeat("a", noteMaxChars+one)
	for _, tc := range []struct{ body, code string }{{"   ", "empty"}, {long, "too_long"}} {
		form := url.Values{"context": {"staff-token"}, "body": {tc.body}, "return": {"widget"}}
		req := httptest.NewRequest("POST", "/api/notes", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "msg="+tc.code) ||
			!strings.HasPrefix(rec.Header().Get("Location"), Prefix+"/widget?") {
			t.Errorf("form %s: %d %s", tc.code, rec.Code, rec.Header().Get("Location"))
		}
		raw, _ := json.Marshal(map[string]string{"body": tc.body})
		req = httptest.NewRequest("POST", "/api/notes", strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Togavsu-Context-Token", "staff-token")
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"code":"`+tc.code+`"`) {
			t.Errorf("json %s: %d %s", tc.code, rec.Code, rec.Body.String())
		}
	}
	// A note of exactly the limit passes the text check (it then needs the database).
	if _, err := noteBody(formRequest(strings.Repeat("é", noteMaxChars))); err != nil {
		t.Fatalf("a %d-character note was refused: %v", noteMaxChars, err)
	}
}

// A form may only name one of the module's own pages to go back to.
func TestReturnStaysInModule(t *testing.T) {
	h := New(Config{Core: fakeCore(t).URL, Token: "module-token"}).Handler()
	form := url.Values{"context": {"staff-token"}, "body": {""}, "return": {"https://example.com/"}}
	req := httptest.NewRequest("POST", "/api/notes", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity || rec.Header().Get("Location") != "" {
		t.Fatalf("%d %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestStaticFiles(t *testing.T) {
	h := New(Config{}).Handler()
	for path, want := range map[string]int{"/static/style.css": 200, "/static/app.js": 200, "/static/page.html": 404, "/static/..%2fnotes.go": 404} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != want {
			t.Errorf("%s = %d, want %d", path, rec.Code, want)
		}
	}
}

func formRequest(body string) *http.Request {
	req := httptest.NewRequest("POST", "/api/notes", strings.NewReader(url.Values{"body": {body}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req
}

// An agent sends the context token in the X-Togavsu-Context-Token header. Each JSON
// endpoint refuses a missing or forged token and a client sign-in before it reads or
// writes anything.
func TestAgentToken(t *testing.T) {
	h := New(Config{Core: fakeCore(t).URL, Token: "module-token"}).Handler()
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/notes"}, {"POST", "/api/notes"}, {"PATCH", "/api/notes/abc"}, {"DELETE", "/api/notes/abc"},
	} {
		for token, want := range map[string]int{"": http.StatusUnauthorized, "forged": http.StatusUnauthorized, "client-token": http.StatusNotFound} {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"body":"hi"}`))
			req.Header.Set("Content-Type", "application/json")
			if token != "" {
				req.Header.Set("X-Togavsu-Context-Token", token)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != want || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
				t.Errorf("%s %s as %q = %d %s, want %d", tc.method, tc.path, token, rec.Code, rec.Header().Get("Content-Type"), want)
			}
		}
	}
}
