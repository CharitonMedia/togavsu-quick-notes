package acceptance

import (
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

var (
	panelIDs = regexp.MustCompile(`<section class="card panel" id="panel-([a-z]+)">`)
	field    = func(body, name string) string {
		m := regexp.MustCompile(`name="` + name + `" value="([^"]*)"`).FindStringSubmatch(body)
		if m == nil {
			return ""
		}
		return html.UnescapeString(m[1])
	}
)

func panels(body string) []string {
	var ids []string
	for _, m := range panelIDs.FindAllStringSubmatch(body, -1) {
		ids = append(ids, m[1])
	}
	return ids
}

// A staff user arranges the Quick Notes tab through the core's frame: the core lists
// the page for agents, the move shows on the next draw for that user only, and the
// attorney's tab keeps the standard order.
func TestStaffArrangesTab(t *testing.T) {
	k := installed(t)
	page := modulekit.LayoutPageID(id, "notes")
	if list := k.Staff.Must(http.StatusOK, "GET", "/api/v1/layout-pages", nil); !strings.Contains(list.Body, `"`+page+`"`) {
		t.Fatalf("layout-pages lacks %s: %s", page, list.Body)
	}
	tab := k.Tab(coretest.Staff, id, "notes", "")
	if tab.Code != http.StatusOK || !slices.Equal(panels(tab.Body), []string{"add", "notes"}) || !strings.Contains(tab.Body, `id="page-setups"`) {
		t.Fatalf("standard tab: %d %v", tab.Code, panels(tab.Body))
	}
	form := url.Values{"context": {field(tab.Body, "context")}, "page": {"notes"}, "back": {field(tab.Body, "back")},
		"csrf": {field(tab.Body, "csrf")}, "panel": {"notes"}, "op": {"up"}, "past": {"add"}}
	if r := k.Staff.Do("POST", "/m/"+id+"/layout/panel", form, "X-CSRF-Token", ""); r.Code != http.StatusSeeOther || !strings.HasPrefix(r.Loc, "/m/"+id+"/notes?") {
		t.Fatalf("move: %d %s %s", r.Code, r.Loc, r.Body)
	}
	if tab = k.Tab(coretest.Staff, id, "notes", ""); !slices.Equal(panels(tab.Body), []string{"notes", "add"}) {
		t.Fatalf("after the move: %v", panels(tab.Body))
	}
	if tab = k.Tab(coretest.Attorney, id, "notes", ""); !slices.Equal(panels(tab.Body), []string{"add", "notes"}) {
		t.Fatalf("the attorney's tab changed: %v", panels(tab.Body))
	}
}

// An agent arranges the tab through the module's JSON endpoints on the real core: the
// change shows on the next read and on the drawn tab, an undeclared page answers 404,
// and the attorney's arrangement stays standard.
func TestStaffArrangesTabThroughAPI(t *testing.T) {
	k := installed(t)
	shown := func(r coretest.Resp) []string {
		var a struct {
			Panels []struct {
				ID     string `json:"id"`
				Hidden bool   `json:"hidden"`
			} `json:"panels"`
		}
		if err := json.Unmarshal([]byte(r.Body), &a); err != nil {
			t.Fatalf("arrangement: %d %s", r.Code, r.Body)
		}
		var ids []string
		for _, p := range a.Panels {
			if !p.Hidden {
				ids = append(ids, p.ID)
			}
		}
		return ids
	}
	staff := k.ContextFor(coretest.Staff, id, "")
	api := func(tok, method, path string, body any) coretest.Resp {
		return k.NewClient().Do(method, "/m/"+id+"/api/layouts/"+path, body, coretest.ContextHeader, tok)
	}
	if r := api(staff, "GET", "notes", nil); r.Code != http.StatusOK || !slices.Equal(shown(r), []string{"add", "notes"}) {
		t.Fatalf("standard read: %d %s", r.Code, r.Body)
	}
	if r := api(staff, "POST", "notes/panels/notes/up", map[string]any{"past": "add"}); r.Code != http.StatusOK || !slices.Equal(shown(r), []string{"notes", "add"}) {
		t.Fatalf("move: %d %s", r.Code, r.Body)
	}
	if r := api(staff, "POST", "notes/panels/add/hide", nil); r.Code != http.StatusOK || !slices.Equal(shown(r), []string{"notes"}) {
		t.Fatalf("hide: %d %s", r.Code, r.Body)
	}
	if tab := k.Tab(coretest.Staff, id, "notes", ""); !slices.Equal(panels(tab.Body), []string{"notes"}) {
		t.Fatalf("drawn tab after the API changes: %v", panels(tab.Body))
	}
	if r := api(staff, "GET", "not-a-screen", nil); r.Code != http.StatusNotFound {
		t.Fatalf("undeclared page: %d %s", r.Code, r.Body)
	}
	if r := api(k.ContextFor(coretest.Attorney, id, ""), "GET", "notes", nil); r.Code != http.StatusOK || !slices.Equal(shown(r), []string{"add", "notes"}) {
		t.Fatalf("attorney read: %d %s", r.Code, r.Body)
	}
}
