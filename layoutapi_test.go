package quicknotes

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// testToken is a fake token made at run time; tests carry no token written in the code.
func testToken(t *testing.T) string {
	t.Helper()
	b := make([]byte, idBytes)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// apiCore is a fake core for the layout endpoints. It knows one staff context token and
// one client token, answers every layout call with status and body, and records what the
// module sent.
type apiCore struct {
	staff, client string
	mu            sync.Mutex
	status        int
	body          string
	seen          []apiCall
}

type apiCall struct{ Method, Path, Auth, Context, Key, Body string }

func (c *apiCore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/v1/modules/"+ID+"/context-tokens/verify" {
		role := map[string]string{c.staff: "staff", c.client: "client"}[r.Header.Get("X-Togavsu-Context-Token")]
		if role == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"viewer_user_id": "u-" + role, "roles": []string{role}})
		return
	}
	raw, _ := io.ReadAll(r.Body)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seen = append(c.seen, apiCall{r.Method, r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("X-Togavsu-Context-Token"), r.Header.Get(idempotencyHeader), string(raw)})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(c.status)
	_, _ = io.WriteString(w, c.body)
}

func (c *apiCore) calls() []apiCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]apiCall(nil), c.seen...)
}

func (c *apiCore) answer(status int, body string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status, c.body = status, body
}

// newAPICore starts the fake core and a module that calls it, with the module's token.
func newAPICore(t *testing.T) (*apiCore, http.Handler, string) {
	t.Helper()
	c := &apiCore{staff: testToken(t), client: testToken(t), status: http.StatusOK}
	srv := httptest.NewServer(c)
	t.Cleanup(srv.Close)
	modTok := testToken(t)
	return c, New(Config{Core: srv.URL, Token: modTok}).Handler(), modTok
}

func call(h http.Handler, method, path, tok, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if tok != "" {
		r.Header.Set("X-Togavsu-Context-Token", tok)
	}
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func sameJSON(a, b string) bool {
	if a == "" || b == "" {
		return a == b
	}
	var x, y any
	if json.Unmarshal([]byte(a), &x) != nil || json.Unmarshal([]byte(b), &y) != nil {
		return false
	}
	xs, _ := json.Marshal(x)
	ys, _ := json.Marshal(y)
	return string(xs) == string(ys)
}

// Each layout endpoint makes the matching call to the core for the tab, as the viewer,
// with the body the kit sends, and answers the arrangement.
func TestLayoutAPIForwardsEachCall(t *testing.T) {
	core, h, modTok := newAPICore(t)
	core.answer(http.StatusOK, `{"page":"m.quick-notes.notes","title":"Quick Notes tab","panels":[{"id":"add","column":"main"},{"id":"notes","column":"main","order":1}],"setups":[],"reset_options":[],"current":"","setup_limit":10,"can_save":true}`)
	base := "/api/v1/modules/" + ID + "/layout-pages/notes"
	for _, tc := range []struct{ method, path, body, corePath, coreBody string }{
		{"GET", "/api/layouts/notes", "", base, ""},
		{"POST", "/api/layouts/notes/panels/notes/up", `{"past":"add"}`, base + "/panels/notes/up", `{"past":"add"}`},
		{"POST", "/api/layouts/notes/panels/add/side", "", base + "/panels/add/side", `{"past":""}`},
		{"POST", "/api/layouts/notes/setups", `{"name":" Mine ","default":true}`, base + "/setups", `{"name":"Mine","default":true}`},
		{"POST", "/api/layouts/notes/setups/s-1/apply", "", base + "/setups/s-1/apply", ""},
		{"POST", "/api/layouts/notes/setups/s-1/default", "", base + "/setups/s-1/default", ""},
		{"POST", "/api/layouts/notes/setups/s-1/rename", `{"name":"Daily"}`, base + "/setups/s-1/rename", `{"name":"Daily"}`},
		{"POST", "/api/layouts/notes/setups/s-1/overwrite", "", base + "/setups/s-1/overwrite", `{}`},
		{"DELETE", "/api/layouts/notes/setups/s-1", "", base + "/setups/s-1", ""},
		{"POST", "/api/layouts/notes/reset", `{"setup_id":"s-2"}`, base + "/reset", `{"setup_id":"s-2"}`},
		{"POST", "/api/layouts/notes/role-layout", `{"role":"staff"}`, base + "/role-layout", `{"role":"staff"}`},
	} {
		w := call(h, tc.method, tc.path, core.staff, tc.body)
		var out struct {
			Page string `json:"page"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if w.Code != http.StatusOK || out.Page != "m.quick-notes.notes" {
			t.Errorf("%s %s: %d %s", tc.method, tc.path, w.Code, w.Body.String())
			continue
		}
		seen := core.calls()
		got := seen[len(seen)-one]
		if got.Method != tc.method || got.Path != tc.corePath || got.Auth != "Bearer "+modTok || got.Context != core.staff || !sameJSON(got.Body, tc.coreBody) {
			t.Errorf("%s %s reached the core as %s %s (module token %t, context %t) body %s", tc.method, tc.path, got.Method, got.Path,
				got.Auth == "Bearer "+modTok, got.Context == core.staff, got.Body)
		}
	}
}

// The core's refusals come back as the module's {code, message} with a fitting status.
func TestLayoutAPIMapsCoreErrors(t *testing.T) {
	core, h, _ := newAPICore(t)
	for _, tc := range []struct {
		status   int
		code     string
		want     int
		wantCode string
	}{
		{http.StatusUnprocessableEntity, "validation", http.StatusBadRequest, "invalid"},
		{http.StatusForbidden, "forbidden", http.StatusForbidden, "forbidden"},
		{http.StatusNotFound, "not_found", http.StatusNotFound, "not_found"},
		{http.StatusConflict, "layout_limit", http.StatusConflict, "layout_limit"},
		{http.StatusConflict, "conflict", http.StatusConflict, "conflict"},
		{http.StatusConflict, "idempotency_conflict", http.StatusConflict, "idempotency_conflict"},
		{http.StatusForbidden, "scope_denied", http.StatusForbidden, "scope_denied"},
		{http.StatusUnauthorized, "unauthenticated", http.StatusUnauthorized, "unauthorized"},
		{http.StatusInternalServerError, "", http.StatusBadGateway, "unavailable"},
	} {
		core.answer(tc.status, `{"code":"`+tc.code+`","message":"refused"}`)
		w := call(h, http.MethodPost, "/api/layouts/notes/setups", core.staff, `{"name":"Mine"}`)
		var p map[string]string
		_ = json.Unmarshal(w.Body.Bytes(), &p)
		if w.Code != tc.want || p["code"] != tc.wantCode || p["message"] == "" {
			t.Errorf("core %d %q: answered %d %s", tc.status, tc.code, w.Code, w.Body.String())
		}
	}
}

// An undeclared page, an op that isn't one, a bad body, no token, and a client sign-in
// are refused without a layout call; a change the core only acknowledges is passed on.
func TestLayoutAPIRefusals(t *testing.T) {
	core, h, _ := newAPICore(t)
	core.answer(http.StatusOK, `{"acknowledged":true}`)
	for _, tc := range []struct {
		method, path, tok, body string
		want                    int
	}{
		{"GET", "/api/layouts/home", core.staff, "", http.StatusNotFound},
		{"GET", "/api/layouts/m.quick-notes.notes", core.staff, "", http.StatusNotFound},
		{"POST", "/api/layouts/widget/panels/add/hide", core.staff, "", http.StatusNotFound},
		{"POST", "/api/layouts/notes/panels/add/sideways", core.staff, "", http.StatusBadRequest},
		{"POST", "/api/layouts/notes/setups", core.staff, "{not json", http.StatusBadRequest},
		{"GET", "/api/layouts/notes", "", "", http.StatusUnauthorized},
		{"GET", "/api/layouts/notes", testToken(t), "", http.StatusUnauthorized},
		{"GET", "/api/layouts/notes", core.client, "", http.StatusNotFound},
	} {
		if w := call(h, tc.method, tc.path, tc.tok, tc.body); w.Code != tc.want {
			t.Errorf("%s %s: %d %s, want %d", tc.method, tc.path, w.Code, w.Body.String(), tc.want)
		}
	}
	if n := len(core.calls()); n != zero {
		t.Fatalf("refused calls reached the core's layouts %d times", n)
	}
	if w := call(h, http.MethodPost, "/api/layouts/notes/panels/add/hide", core.staff, ""); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"acknowledged":true}` {
		t.Errorf("acknowledged: %d %s", w.Code, w.Body.String())
	}
}

// With no core address or token, a layout call says layouts aren't available and never
// panics.
func TestLayoutAPINotAvailableWithoutCore(t *testing.T) {
	for _, c := range []Config{{}, {Core: "http://core.invalid"}, {Token: testToken(t)}} {
		w := call(New(c).Handler(), http.MethodGet, "/api/layouts/notes", testToken(t), "")
		if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), `"unavailable"`) {
			t.Errorf("core set %t, token set %t: %d %s", c.Core != "", c.Token != "", w.Code, w.Body.String())
		}
	}
}
