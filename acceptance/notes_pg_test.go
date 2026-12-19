// Package acceptance runs Quick Notes on the real core (pkg/modulekit/coretest): the
// module is installed from its signed package, approved on the admin's Modules tab, and
// served in this process with the deployment's own token and database login. It needs a
// Postgres superuser URL in TOGAVSU_TEST_DATABASE_URL.
package acceptance

import (
	"crypto/ed25519"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	quicknotes "github.com/CharitonMedia/togavsu-quick-notes"
	"github.com/CharitonMedia/togavsu/pkg/modulekit"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

const id = quicknotes.ID

type kit struct {
	*coretest.Core
	t      *testing.T
	signed []byte
}

// newKit starts the core, serves the module, and builds its signed package with a
// throwaway key, without installing it.
func newKit(t *testing.T) *kit {
	t.Helper()
	c := coretest.New(t)
	c.Serve(id, func(m coretest.Module) http.Handler {
		return quicknotes.New(quicknotes.Config{Core: m.CoreURL, Token: m.Token, DB: m.DB}).Handler()
	})
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	files, err := quicknotes.Files()
	if err != nil {
		t.Fatal(err)
	}
	signed, _, err := modulekit.BuildInstallable(priv, files)
	if err != nil {
		t.Fatal(err)
	}
	c.TrustKey("Quick Notes test key", pub)
	return &kit{Core: c, t: t, signed: signed}
}

func installed(t *testing.T) *kit {
	t.Helper()
	k := newKit(t)
	k.Install(k.signed)
	k.ApproveAll(id)
	return k
}

var (
	csrfField = regexp.MustCompile(`name="csrf" value="([^"]+)"`)
	frameSrc  = regexp.MustCompile(`src="(/m/` + id + `/[^"]+)"`)
)

// form posts a note form the way a sandboxed frame does: no cookie, the context token in
// the form.
func (k *kit) form(path, tok string, v url.Values) coretest.Resp {
	k.t.Helper()
	v.Set("context", tok)
	return k.NewClient().Do("POST", "/m/"+id+path, v)
}

// list reads the viewer's notes through the JSON endpoint an agent uses.
func (k *kit) list(tok string) []any {
	k.t.Helper()
	r := k.NewClient().Do("GET", "/m/"+id+"/api/notes", nil, coretest.ContextHeader, tok)
	if r.Code != http.StatusOK {
		k.t.Fatalf("list: %d %s", r.Code, r.Body)
	}
	data, _ := r.JSON["data"].([]any)
	return data
}

// moduleCount counts rows through the module's own database login.
func (k *kit) moduleCount(q string, args ...any) int {
	k.t.Helper()
	var n int
	if err := k.ModuleDB(id).QueryRow(q, args...).Scan(&n); err != nil {
		k.t.Fatal(err)
	}
	return n
}

func noteID(t *testing.T, notes []any, i int) string {
	t.Helper()
	n, _ := notes[i].(map[string]any)
	s, _ := n["id"].(string)
	if s == "" {
		t.Fatalf("note %d has no id: %v", i, notes)
	}
	return s
}

// The install screen asks for three permissions with their reasons and no internet. Nothing
// runs before approval; after it, the schema exists and the widget is on offer.
func TestInstall(t *testing.T) {
	k := newKit(t)
	k.Install(k.signed)
	if len(k.Runtime.Deployments()) != 0 || k.SchemaExists(id) {
		t.Fatal("the module ran before approval")
	}
	tab := html.UnescapeString(k.Admin.Must(http.StatusOK, "GET", "/admin?tab=modules", nil).Body)
	if !strings.Contains(tab, `name="scope:firm:read"`) || !strings.Contains(tab, "Show the time each note was saved in your firm's time zone.") {
		t.Fatal("the Modules tab doesn't offer firm:read with its reason")
	}
	for _, p := range []string{"layouts:read", "layouts:write"} {
		if !strings.Contains(tab, `name="scope:`+p+`"`) {
			t.Fatalf("the Modules tab doesn't offer %s", p)
		}
	}
	// Each decision is a pair of radio buttons, Approve and Decline.
	if n := strings.Count(tab, `value="approve"`); n != 3 {
		t.Fatalf("the Modules tab asks for %d decisions, want 3", n)
	}
	k.ApproveAll(id)
	if !k.SchemaExists(id) || len(k.Runtime.Deployments()) == 0 {
		t.Fatal("approval didn't deploy the module")
	}
	if n := k.moduleCount(`SELECT count(*) FROM mod_quick_notes.sticky_notes`); n != 0 {
		t.Fatalf("%d notes after install", n)
	}
	if w := k.Staff.Must(http.StatusOK, "GET", "/api/v1/widgets", nil); !strings.Contains(w.Body, id) {
		t.Fatalf("the widget isn't on offer: %s", w.Body)
	}
	k.Uninstall(id, true)
	if k.SchemaExists(id) {
		t.Fatal("uninstall with delete kept the schema")
	}
}

// Add, edit, and delete through the widget's forms; each person sees only their own.
func TestNotes(t *testing.T) {
	k := installed(t)
	staff := k.ContextFor(coretest.Staff, id, "")
	attorney := k.ContextFor(coretest.Attorney, id, "")

	r := k.form("/api/notes", staff, url.Values{"body": {"Call the clerk <b>Monday</b>"}, "return": {"widget"}})
	if r.Code != http.StatusSeeOther || !strings.HasPrefix(r.Loc, "/m/"+id+"/widget?") || strings.Contains(r.Loc, "msg=") {
		t.Fatalf("add: %d %s", r.Code, pathOnly(r.Loc))
	}
	page := k.NewClient().Do("GET", r.Loc, nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Body, "Call the clerk &lt;b&gt;Monday&lt;/b&gt;") {
		t.Fatalf("widget after add: %d %s", page.Code, page.Body)
	}
	notes := k.list(staff)
	if len(notes) != 1 {
		t.Fatalf("staff has %d notes", len(notes))
	}
	nid := noteID(t, notes, 0)

	// Another person sees none of it and can't change or delete it.
	if len(k.list(attorney)) != 0 {
		t.Fatal("the attorney sees the staff member's note")
	}
	if r := k.form("/api/notes/"+nid, attorney, url.Values{"body": {"mine now"}}); r.Code != http.StatusNotFound {
		t.Fatalf("attorney edit: %d", r.Code)
	}
	if r := k.form("/api/notes/"+nid+"/delete", attorney, url.Values{}); r.Code != http.StatusNotFound {
		t.Fatalf("attorney delete: %d", r.Code)
	}

	// The owner edits it from the Home tab.
	r = k.form("/api/notes/"+nid, staff, url.Values{"body": {"Call the clerk Tuesday"}, "return": {"notes"}})
	if r.Code != http.StatusSeeOther || !strings.HasPrefix(r.Loc, "/m/"+id+"/notes?") || strings.Contains(r.Loc, "msg=") {
		t.Fatalf("edit: %d %s", r.Code, pathOnly(r.Loc))
	}
	if n := k.moduleCount(`SELECT count(*) FROM mod_quick_notes.sticky_notes WHERE id = $1 AND body = 'Call the clerk Tuesday' AND user_id = $2`, nid, k.Staff.ID); n != 1 {
		t.Fatal("the edit wasn't saved for its owner")
	}

	// And deletes it.
	r = k.form("/api/notes/"+nid+"/delete", staff, url.Values{"return": {"widget"}})
	if r.Code != http.StatusSeeOther || strings.Contains(r.Loc, "msg=") || len(k.list(staff)) != 0 {
		t.Fatalf("delete: %d %s", r.Code, pathOnly(r.Loc))
	}
	r = k.form("/api/notes/"+nid+"/delete", staff, url.Values{"return": {"widget"}})
	if !strings.Contains(r.Loc, "msg=missing") {
		t.Fatalf("second delete: %s", pathOnly(r.Loc))
	}

	// An agent with the same context token uses JSON.
	add := k.NewClient().Do("POST", "/m/"+id+"/api/notes", map[string]string{"body": "From an agent"}, coretest.ContextHeader, staff)
	if add.Code != http.StatusCreated || add.JSON["body"] != "From an agent" {
		t.Fatalf("json add: %d %s", add.Code, add.Body)
	}
	del := k.NewClient().Do("DELETE", "/m/"+id+"/api/notes/"+add.JSON["id"].(string), nil, coretest.ContextHeader, staff)
	if del.Code != http.StatusNoContent {
		t.Fatalf("json delete: %d %s", del.Code, del.Body)
	}
}

// The widget on the Home page frames the module's page. A post with the signed-in
// browser's cookie needs the frame CSRF token the page carries.
func TestWidgetFrameAndCSRF(t *testing.T) {
	k := installed(t)
	shell := k.Staff.Must(http.StatusOK, "GET", "/modules/"+id+"/widgets/notes", nil)
	m := frameSrc.FindStringSubmatch(shell.Body)
	if m == nil {
		t.Fatalf("no widget frame: %s", shell.Body)
	}
	page := k.Staff.Do("GET", html.UnescapeString(m[1]), nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Body, "No notes yet") {
		t.Fatalf("widget: %d %s", page.Code, page.Body)
	}
	c := csrfField.FindStringSubmatch(page.Body)
	if c == nil {
		t.Fatal("the widget's form carries no frame CSRF token")
	}
	tok := k.ContextFor(coretest.Staff, id, "")
	v := url.Values{"context": {tok}, "body": {"cookie post"}, "return": {"widget"}}
	if r := k.Staff.Do("POST", "/m/"+id+"/api/notes", v, "X-CSRF-Token", ""); r.Code != http.StatusForbidden {
		t.Fatalf("cookie post without the frame token: %d %s", r.Code, r.Body)
	}
	v.Set("csrf", html.UnescapeString(c[1]))
	if r := k.Staff.Do("POST", "/m/"+id+"/api/notes", v, "X-CSRF-Token", ""); r.Code != http.StatusSeeOther || strings.Contains(r.Loc, "msg=") {
		t.Fatalf("cookie post with the frame token: %d %s %s", r.Code, r.Loc, r.Body)
	}
	if len(k.list(tok)) != 1 {
		t.Fatal("the cookie post didn't save")
	}
	// The Home tab frames the same notes.
	if tab := k.Tab(coretest.Staff, id, "notes", ""); tab.Code != http.StatusOK || !strings.Contains(tab.Body, "cookie post") {
		t.Fatalf("tab: %d %s", tab.Code, tab.Body)
	}
}

// The admin's max_notes setting caps how many notes one person keeps.
func TestMaxNotesSetting(t *testing.T) {
	k := installed(t)
	k.Admin.Must(http.StatusOK, "PUT", "/api/v1/modules/"+id+"/settings", map[string]string{"max_notes": "2"})
	tok := k.ContextFor(coretest.Staff, id, "")
	for i, want := range []string{"", "", "msg=full"} {
		r := k.form("/api/notes", tok, url.Values{"body": {"note"}, "return": {"widget"}})
		if r.Code != http.StatusSeeOther || (want == "" && strings.Contains(r.Loc, "msg=")) || (want != "" && !strings.Contains(r.Loc, want)) {
			t.Fatalf("add %d: %d %s", i, r.Code, r.Loc)
		}
	}
	if len(k.list(tok)) != 2 {
		t.Fatal("the cap let a third note in")
	}
	// The cap is per person: the attorney still has room.
	if r := k.form("/api/notes", k.ContextFor(coretest.Attorney, id, ""), url.Values{"body": {"note"}, "return": {"widget"}}); strings.Contains(r.Loc, "msg=") {
		t.Fatalf("attorney add: %s", r.Loc)
	}
}
