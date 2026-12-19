package quicknotes

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

var panelIDs = regexp.MustCompile(`<section class="card panel" id="panel-([a-z]+)">`)

// tab draws the Quick Notes tab for r without the database: no notes.
func tab(t *testing.T, s *Server, r *http.Request) (string, []string) {
	t.Helper()
	d := pageData{Page: "notes", Context: r.URL.Query().Get("context"), Max: noteMaxChars, Zone: time.UTC}
	d.Layout, d.Live = s.layout(r, viewer{Token: contextToken(r)})
	d.Main, d.Side = d.Layout.Column("", false), d.Layout.Column("", true)
	var buf bytes.Buffer
	if err := pages.ExecuteTemplate(&buf, "page", d); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range panelIDs.FindAllStringSubmatch(buf.String(), -1) {
		ids = append(ids, m[one])
	}
	return buf.String(), ids
}

// layoutCore answers the context-token check and keeps the tab's arrangement, moving a
// panel past another the way the core does.
func layoutCore(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	a := standardLayout
	a.Panels = slices.Clone(a.Panels)
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		if r.URL.Path == "/api/v1/modules/"+ID+"/context-tokens/verify" {
			_ = json.NewEncoder(w).Encode(map[string]any{"viewer_user_id": "u-staff", "roles": []string{"staff"}})
			return
		}
		if r.URL.Path == "/api/v1/modules/"+ID+"/layout-pages/notes/panels/notes/up" {
			a.Panels[zero], a.Panels[one] = a.Panels[one], a.Panels[zero]
		}
		_ = json.NewEncoder(w).Encode(a)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// The standard layout in layout.go is the manifest's layout_pages entry.
func TestStandardLayoutMatchesManifest(t *testing.T) {
	files, err := Files()
	if err != nil {
		t.Fatal(err)
	}
	m, err := modulekit.ParseManifest(files[modulekit.ManifestFile])
	if err != nil || len(m.LayoutPages) != one || m.LayoutPages[zero].ID != tabLayout {
		t.Fatalf("layout_pages: %+v %v", m.LayoutPages, err)
	}
	var got []string
	for _, p := range m.LayoutPages[zero].Panels {
		got = append(got, p.ID)
	}
	var want []string
	for _, p := range standardLayout.Panels {
		want = append(want, p.ID)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("manifest panels %v, layout.go %v", got, want)
	}
}

// The tab draws its panels in the viewer's order with the setup bar; a Customize post
// changes the order the next draw shows.
func TestTabLayoutRoundTrip(t *testing.T) {
	core, calls := layoutCore(t)
	s := New(Config{Core: core.URL, Token: testToken(t)})
	ctx := testToken(t)
	screen := httptest.NewRequest(http.MethodGet, "/notes?context="+ctx+"&edit=1", nil)
	page, ids := tab(t, s, screen)
	if !slices.Equal(ids, []string{"add", "notes"}) || !strings.Contains(page, `id="page-setups"`) || !strings.Contains(page, `action="/m/quick-notes/layout/panel"`) {
		t.Fatalf("standard tab: %v, setup bar %t", ids, strings.Contains(page, `id="page-setups"`))
	}
	f := url.Values{"context": {ctx}, "page": {"notes"}, "back": {"/m/quick-notes/notes?context=" + ctx}, "panel": {"notes"}, "op": {"up"}, "past": {"add"}}
	r := httptest.NewRequest(http.MethodPost, "/layout/panel", strings.NewReader(f.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, r)
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/m/quick-notes/notes?") {
		t.Fatalf("panel post: %d, back to the tab %t", rec.Code, strings.HasPrefix(rec.Header().Get("Location"), "/m/quick-notes/notes?"))
	}
	if _, ids = tab(t, s, screen); !slices.Equal(ids, []string{"notes", "add"}) {
		t.Fatalf("after the move: %v (core calls %v)", ids, *calls)
	}
}

// Without a core to answer, the tab draws the standard order and no setup bar; the
// widget never has one.
func TestTabFallBackWithNoCore(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	page, ids := tab(t, New(Config{Core: gone.URL, Token: testToken(t)}), httptest.NewRequest(http.MethodGet, "/notes?context="+testToken(t)+"&edit=1", nil))
	if !slices.Equal(ids, []string{"add", "notes"}) || strings.Contains(page, "page-setups") || strings.Contains(page, "/ui/static/app.css") {
		t.Fatalf("fallback: %v", ids)
	}
	var buf bytes.Buffer
	if err := pages.ExecuteTemplate(&buf, "page", pageData{Page: "widget", Zone: time.UTC}); err != nil || strings.Contains(buf.String(), "panel") {
		t.Fatalf("widget: %v %s", err, buf.String())
	}
}

// A note form's message shows once: the layout forms go back to the tab without it, and
// keep the context token.
func TestTabLayoutBackDropsMessage(t *testing.T) {
	core, _ := layoutCore(t)
	ctx := testToken(t)
	page, _ := tab(t, New(Config{Core: core.URL, Token: testToken(t)}), httptest.NewRequest(http.MethodGet, "/notes?context="+ctx+"&msg=full", nil))
	back := regexp.MustCompile(`name="back" value="([^"]*)"`).FindStringSubmatch(page)
	if back == nil || strings.Contains(back[one], "msg=") || !strings.Contains(back[one], "context="+ctx) {
		t.Fatalf("back field found %t, keeps the message %t", back != nil, back != nil && strings.Contains(back[one], "msg="))
	}
}
