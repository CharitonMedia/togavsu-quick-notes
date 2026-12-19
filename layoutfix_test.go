package quicknotes

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// A duplicate setup name on save and on rename is the core's conflict; the module
// answers 409 conflict, not an outage.
func TestLayoutAPIConflictOnSaveAndRename(t *testing.T) {
	core, h, _ := newAPICore(t)
	core.answer(http.StatusConflict, `{"code":"conflict","message":"you already have a setup with that name"}`)
	for _, path := range []string{"/api/layouts/notes/setups", "/api/layouts/notes/setups/s-1/rename"} {
		w := call(h, http.MethodPost, path, core.staff, `{"name":"Daily"}`)
		var p map[string]string
		_ = json.Unmarshal(w.Body.Bytes(), &p)
		if w.Code != http.StatusConflict || p["code"] != "conflict" || p["message"] == "" {
			t.Errorf("POST %s: %d %s", path, w.Code, w.Body.String())
		}
	}
}

// The caller's Idempotency-Key reaches the core on a layout write, and openapi.json lists
// the optional header on every layout write.
func TestLayoutAPIPassesIdempotencyKey(t *testing.T) {
	core, h, _ := newAPICore(t)
	core.answer(http.StatusOK, `{"acknowledged":true}`)
	key := testToken(t)
	r := httptest.NewRequest(http.MethodPost, "/api/layouts/notes/panels/notes/up", strings.NewReader(`{"past":"add"}`))
	r.Header.Set(modulekit.ContextHeader, core.staff)
	r.Header.Set(idempotencyHeader, key)
	h.ServeHTTP(httptest.NewRecorder(), r)
	seen := core.calls()
	if len(seen) == zero || seen[len(seen)-one].Key != key {
		t.Fatal("the core did not get the caller's Idempotency-Key")
	}
	call(h, http.MethodGet, "/api/layouts/notes", core.staff, "")
	if seen = core.calls(); seen[len(seen)-one].Key != "" {
		t.Fatal("a call without a key sent one to the core")
	}
	for op, spec := range operations(t) {
		method, path, _ := strings.Cut(op, " ")
		if !strings.HasPrefix(path, "/api/layouts/") || method == http.MethodGet {
			continue
		}
		raw, _ := json.Marshal(spec["parameters"])
		if !strings.Contains(string(raw), `"#/components/parameters/IdempotencyKey"`) {
			t.Errorf("%s does not list the Idempotency-Key header", op)
		}
	}
	var doc struct {
		Components struct {
			Parameters map[string]struct {
				Name, In string
				Required bool
			} `json:"parameters"`
		} `json:"components"`
	}
	if err := json.Unmarshal(openapiJSON, &doc); err != nil {
		t.Fatal(err)
	}
	if p := doc.Components.Parameters["IdempotencyKey"]; p.Name != idempotencyHeader || p.In != "header" || p.Required {
		t.Fatalf("IdempotencyKey parameter: %+v", p)
	}
}

// When the core can't be reached, or fails, while checking the context token, the
// caller gets 502; only the core's refusal of the token is 401.
func TestTokenCheckOutageIsNotUnauthorized(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failing.Close()
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer refusing.Close()
	for _, tc := range []struct {
		name, core string
		want       int
	}{{"unreachable", gone.URL, http.StatusBadGateway}, {"failing", failing.URL, http.StatusBadGateway}, {"refusing", refusing.URL, http.StatusUnauthorized}} {
		h := New(Config{Core: tc.core, Token: testToken(t)}).Handler()
		for _, path := range []string{"/api/layouts/notes", "/api/notes"} {
			if w := call(h, http.MethodGet, path, testToken(t), ""); w.Code != tc.want {
				t.Errorf("%s core, %s: %d %s", tc.name, path, w.Code, w.Body.String())
			}
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/notes?context="+testToken(t), nil))
		if w.Code != tc.want {
			t.Errorf("%s core, the tab: %d", tc.name, w.Code)
		}
	}
}

// A core that takes the layout read and never answers does not hold the tab: it draws
// in the manifest's order, without the setup bar, within the wait.
func TestTabDrawsWhenLayoutStalls(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	s := New(Config{Core: srv.URL, Token: testToken(t)})
	start := time.Now()
	page, ids := tab(t, s, httptest.NewRequest(http.MethodGet, "/notes?context="+testToken(t), nil))
	took := time.Since(start)
	if !slices.Equal(ids, []string{"add", "notes"}) || strings.Contains(page, "page-setups") {
		t.Fatalf("stalled core drew %v", ids)
	}
	if took > layoutWait+layoutWait/time.Duration(two) {
		t.Fatalf("the tab waited %s for a stalled core; the wait is %s", took, layoutWait)
	}
}

// tokenCore verifies any context token as staff, records the tokens the layout calls
// carry, and answers the tab's arrangement.
func tokenCore(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	var layoutTokens []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/modules/"+ID+"/context-tokens/verify" {
			_ = json.NewEncoder(w).Encode(map[string]any{"viewer_user_id": "u-staff", "roles": []string{"staff"}})
			return
		}
		if strings.Contains(r.URL.Path, "/layout-pages/") {
			layoutTokens = append(layoutTokens, r.Method+" "+r.Header.Get(modulekit.ContextHeader))
		}
		a := standardLayout
		a.Page = modulekit.LayoutPageID(ID, tabLayout)
		_ = json.NewEncoder(w).Encode(a)
	}))
	t.Cleanup(srv.Close)
	return srv, &layoutTokens
}

// The tab, its layout read and the layout forms act as the one viewer the check
// verified: a header-only tab gives the kit that token, and a form whose context field
// differs from the verified token is refused.
func TestOneViewerTokenPerRequest(t *testing.T) {
	core, layoutTokens := tokenCore(t)
	s := New(Config{Core: core.URL, Token: testToken(t)})
	h := s.Handler()
	header := testToken(t)

	r := httptest.NewRequest(http.MethodGet, "/notes", nil)
	r.Header.Set(modulekit.ContextHeader, header)
	d := pageData{Page: "notes", Context: header, Max: noteMaxChars, Zone: time.UTC}
	d.Layout, d.Live = s.layout(r, viewer{Token: header})
	if !d.Live || !strings.Contains(d.Layout.Back, url.Values{"context": {header}}.Encode()) {
		t.Fatalf("header-only tab: live %t, back carries the verified token %t", d.Live, strings.Contains(d.Layout.Back, url.Values{"context": {header}}.Encode()))
	}

	other := testToken(t)
	query := httptest.NewRequest(http.MethodGet, "/notes?context="+other, nil)
	query.Header.Set(modulekit.ContextHeader, header)
	if v, err := s.viewer(query); err != nil {
		t.Fatal(err)
	} else if lv, _ := s.layout(query, v); lv.Context != v.Token {
		t.Fatal("the layout read used a token other than the verified one")
	}

	post := func(f url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/layout/panel", strings.NewReader(f.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set(modulekit.ContextHeader, header)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	n := len(*layoutTokens)
	if w := post(url.Values{"context": {other}, "page": {"notes"}, "back": {"/m/quick-notes/notes"}, "panel": {"add"}, "op": {"hide"}}); w.Code != http.StatusUnauthorized || len(*layoutTokens) != n {
		t.Fatalf("form with a different context: %d, %d layout calls", w.Code, len(*layoutTokens)-n)
	}
	if w := post(url.Values{"page": {"notes"}, "back": {"/m/quick-notes/notes"}, "panel": {"add"}, "op": {"hide"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("header-only form: %d", w.Code)
	}
	if last := (*layoutTokens)[len(*layoutTokens)-one]; last != "POST "+header {
		t.Fatal("the header-only form did not change the layout as the verified viewer")
	}
}

// The page script's token refresh reaches the layout's Customize and Done links and each
// layout form's way back, so after a refresh a layout change returns to a tab that
// opens. The script runs under node with a small stand-in for the page.
func TestRefreshedTokenReachesLayoutLinks(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed; the script's refresh is checked where it is")
	}
	core, _ := tokenCore(t)
	s := New(Config{Core: core.URL, Token: testToken(t)})
	old, fresh := testToken(t), testToken(t)
	attr := func(page, re string) []string {
		var out []string
		for _, m := range regexp.MustCompile(re).FindAllStringSubmatch(page, -1) {
			out = append(out, html.UnescapeString(m[one]))
		}
		return out
	}
	view, _ := tab(t, s, httptest.NewRequest(http.MethodGet, "/notes?context="+old, nil))
	edit, _ := tab(t, s, httptest.NewRequest(http.MethodGet, "/notes?context="+old+"&edit=1", nil))
	state := map[string]any{
		"href":     "https://firm.example/m/quick-notes/notes?context=" + old,
		"token":    fresh,
		"contexts": append(attr(view, `name="context" value="([^"]*)"`), attr(edit, `name="context" value="([^"]*)"`)...),
		"backs":    append(attr(view, `name="back" value="([^"]*)"`), attr(edit, `name="back" value="([^"]*)"`)...),
		"links":    append(attr(view, `href="([^"]*)" id="edit-layout"`), attr(edit, `href="([^"]*)" id="edit-done"`)...),
	}
	links := state["links"].([]string)
	links = slices.DeleteFunc(links, func(l string) bool { return l == "" })
	state["links"] = links
	if len(links) != two || len(state["backs"].([]string)) == zero {
		t.Fatalf("the drawn tab has %d layout links and %d back fields", len(links), len(state["backs"].([]string)))
	}
	dir := t.TempDir()
	raw, _ := json.Marshal(state)
	statePath, harness := filepath.Join(dir, "state.json"), filepath.Join(dir, "harness.js")
	if err := os.WriteFile(statePath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(harness, []byte(refreshHarness), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, harness, filepath.Join("pages", "app.js"), statePath).Output()
	if err != nil {
		t.Fatalf("node: %v", err)
	}
	var got struct{ Contexts, Backs, Links []string }
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("harness output is not JSON: %v", err)
	}
	for _, list := range [][]string{got.Contexts, got.Backs, got.Links} {
		for _, v := range list {
			if strings.Contains(v, old) || !strings.Contains(v, fresh) {
				t.Fatal("a context field, back field or layout link kept the old token after the refresh")
			}
		}
	}

	f := url.Values{"context": {fresh}, "page": {"notes"}, "back": {got.Backs[zero]}, "panel": {"add"}, "op": {"hide"}, "edit": {"1"}}
	r := httptest.NewRequest(http.MethodPost, "/layout/panel", strings.NewReader(f.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	loc := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.Contains(loc, url.Values{"context": {fresh}}.Encode()) || strings.Contains(loc, old) {
		t.Fatalf("layout change after the refresh: %d, returns with the fresh token %t", w.Code, strings.Contains(loc, fresh))
	}
	if back, _ := tab(t, s, httptest.NewRequest(http.MethodGet, strings.TrimPrefix(loc, Prefix), nil)); !strings.Contains(back, `id="page-setups"`) || strings.Contains(back, old) {
		t.Fatal("the tab the change returned to does not open as the viewer with the fresh token")
	}
	for _, l := range got.Links {
		u, err := url.Parse(l)
		if err != nil || !strings.HasPrefix(u.Path, Prefix+"/notes") || u.Query().Get("context") != fresh {
			t.Fatal("a refreshed layout link does not open the tab with the fresh token")
		}
	}
}

// refreshHarness runs pages/app.js against a stand-in for the page: the context fields,
// back fields and setup bar links it is given, a parent frame that answers the refresh
// with a fresh token, and prints the fields and links afterwards.
const refreshHarness = `
const vm = require("vm"), fs = require("fs");
const [appPath, statePath] = process.argv.slice(2);
const st = JSON.parse(fs.readFileSync(statePath, "utf8"));
const listeners = {};
const parent = { posted: [], postMessage(m) { this.posted.push(m); } };
const field = (v) => ({ value: v });
const contexts = st.contexts.map(field), backs = st.backs.map(field);
const links = st.links.map((h) => ({ h, getAttribute() { return this.h; }, setAttribute(_, v) { this.h = v; } }));
const document = {
  visibilityState: "visible",
  addEventListener() {},
  querySelectorAll(sel) {
    if (sel === "input[name=context]") return contexts;
    if (sel === "input[name=back]") return backs;
    if (sel === "#page-setups a[href]") return links;
    return [];
  },
};
const window = { parent, location: new URL(st.href), addEventListener(t, f) { (listeners[t] = listeners[t] || []).push(f); } };
vm.runInNewContext(fs.readFileSync(appPath, "utf8"), { window, document, URL, setInterval() {} });
listeners.focus.forEach((f) => f());
const ask = parent.posted[0];
listeners.message.forEach((f) => f({ source: parent, data: { type: "togavsu:context.token", request_id: ask.request_id, token: st.token } }));
process.stdout.write(JSON.stringify({ contexts: contexts.map((x) => x.value), backs: backs.map((x) => x.value), links: links.map((l) => l.h) }));
`

// With no side panel the grid takes one column; with every main panel hidden, a side
// panel still sits in the side column. The core's stylesheet follows the device's
// light or dark mode, as this module's does.
func TestTabColumnsAndMode(t *testing.T) {
	d := pageData{Page: "notes", Max: noteMaxChars, Zone: time.UTC, Live: true}
	d.Layout = modulekit.LayoutView{Arrangement: standardLayout}
	d.Main, d.Side = d.Layout.Column("", false), d.Layout.Column("", true)
	var b strings.Builder
	if err := pages.ExecuteTemplate(&b, "page", d); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `<div class="matter-grid one">`) || !strings.Contains(b.String(), `<html lang="en" data-mode="device">`) {
		t.Fatal("no side panel: the grid keeps a side column, or the root has no mode")
	}
	a := standardLayout
	a.Panels = slices.Clone(a.Panels)
	a.Panels[zero].Hidden = true
	a.Panels[one].Side, a.Panels[one].Column = true, "side"
	d.Layout = modulekit.LayoutView{Arrangement: a}
	d.Main, d.Side = d.Layout.Column("", false), d.Layout.Column("", true)
	b.Reset()
	if err := pages.ExecuteTemplate(&b, "page", d); err != nil {
		t.Fatal(err)
	}
	if got := regexp.MustCompile(`\s+`).ReplaceAllString(b.String(), ""); !strings.Contains(got, `<divclass="matter-grid"><divclass="matter-main"></div><divclass="matter-side"><sectionclass="cardpanel"id="panel-notes">`) {
		t.Fatal("with the main column empty, the side panel is not in the side column")
	}
}

// A layout form that can't be read is refused before the viewer check or any change: a
// reset whose setup_id is broken must not open the default arrangement.
func TestLayoutFormRefusesBrokenForm(t *testing.T) {
	core, h, _ := newAPICore(t)
	core.answer(http.StatusOK, `{"acknowledged":true}`)
	for _, body := range []string{
		"page=notes&back=%2Fm%2Fquick-notes%2Fnotes&setup_id=%zz",
		"context=%zz&page=notes&back=%2Fm%2Fquick-notes%2Fnotes",
	} {
		r := httptest.NewRequest(http.MethodPost, "/layout/reset", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set(modulekit.ContextHeader, core.staff)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		core.mu.Lock()
		calls := len(core.seen)
		core.mu.Unlock()
		if w.Code != http.StatusBadRequest || calls != 0 {
			t.Fatalf("broken form: %d, %d layout calls", w.Code, calls)
		}
	}
}

// A layout JSON body is one value: content after it is refused before the core is called.
func TestLayoutAPIRefusesTrailingJSON(t *testing.T) {
	core, h, _ := newAPICore(t)
	core.answer(http.StatusOK, `{"acknowledged":true}`)
	w := call(h, http.MethodPost, "/api/layouts/notes/setups", core.staff, `{"name":"Daily"} {"name":"Other"}`)
	core.mu.Lock()
	calls := len(core.seen)
	core.mu.Unlock()
	if w.Code != http.StatusBadRequest || calls != 0 {
		t.Fatalf("trailing content: %d, %d layout calls", w.Code, calls)
	}
	if w := call(h, http.MethodPost, "/api/layouts/notes/setups", core.staff, "{\"name\":\"Daily\"}\n"); w.Code != http.StatusOK {
		t.Fatalf("one value with a newline: %d", w.Code)
	}
}
