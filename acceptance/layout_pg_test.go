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
		t.Fatalf("layout-pages lacks %s: %d", page, list.Code)
	}
	tab := k.Tab(coretest.Staff, id, "notes", "")
	if tab.Code != http.StatusOK || !slices.Equal(panels(tab.Body), []string{"add", "notes"}) || !strings.Contains(tab.Body, `id="page-setups"`) {
		t.Fatalf("standard tab: %d %v", tab.Code, panels(tab.Body))
	}
	form := url.Values{"context": {field(tab.Body, "context")}, "page": {"notes"}, "back": {field(tab.Body, "back")},
		"csrf": {field(tab.Body, "csrf")}, "panel": {"notes"}, "op": {"up"}, "past": {"add"}}
	if r := k.Staff.Do("POST", "/m/"+id+"/layout/panel", form, "X-CSRF-Token", ""); r.Code != http.StatusSeeOther || !strings.HasPrefix(r.Loc, "/m/"+id+"/notes?") {
		t.Fatalf("move: %d %s", r.Code, pathOnly(r.Loc))
	}
	// The browser follows the form's redirect back to the tab.
	r := k.Staff.Do("POST", "/m/"+id+"/layout/panel", url.Values{"context": form["context"], "page": {"notes"}, "back": form["back"],
		"csrf": form["csrf"], "panel": {"add"}, "op": {"hide"}, "edit": {"1"}}, "X-CSRF-Token", "")
	if r.Code != http.StatusSeeOther {
		t.Fatalf("hide: %d", r.Code)
	}
	if back := k.Staff.Do("GET", r.Loc, nil); back.Code != http.StatusOK || !slices.Equal(panels(back.Body), []string{"notes"}) || !strings.Contains(back.Body, `id="hidden-panels"`) {
		t.Fatalf("the tab the redirect opens: %d %v", back.Code, panels(back.Body))
	}
	show := url.Values{"context": form["context"], "page": {"notes"}, "back": form["back"], "csrf": form["csrf"], "panel": {"add"}, "op": {"show"}}
	if r := k.Staff.Do("POST", "/m/"+id+"/layout/panel", show, "X-CSRF-Token", ""); r.Code != http.StatusSeeOther {
		t.Fatalf("show: %d", r.Code)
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
			t.Fatalf("arrangement: %d %s", r.Code, apiCode(r.Body))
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
		t.Fatalf("standard read: %d %s", r.Code, apiCode(r.Body))
	}
	if r := api(staff, "POST", "notes/panels/notes/up", map[string]any{"past": "add"}); r.Code != http.StatusOK || !slices.Equal(shown(r), []string{"notes", "add"}) {
		t.Fatalf("move: %d %s", r.Code, apiCode(r.Body))
	}
	if r := api(staff, "POST", "notes/panels/add/hide", nil); r.Code != http.StatusOK || !slices.Equal(shown(r), []string{"notes"}) {
		t.Fatalf("hide: %d %s", r.Code, apiCode(r.Body))
	}
	if tab := k.Tab(coretest.Staff, id, "notes", ""); !slices.Equal(panels(tab.Body), []string{"notes"}) {
		t.Fatalf("drawn tab after the API changes: %v", panels(tab.Body))
	}
	if r := api(staff, "GET", "not-a-screen", nil); r.Code != http.StatusNotFound {
		t.Fatalf("undeclared page: %d %s", r.Code, apiCode(r.Body))
	}
	if r := api(k.ContextFor(coretest.Attorney, id, ""), "GET", "notes", nil); r.Code != http.StatusOK || !slices.Equal(shown(r), []string{"add", "notes"}) {
		t.Fatalf("attorney read: %d %s", r.Code, apiCode(r.Body))
	}
}

// A person saves a named default setup through the module's endpoints on the real core,
// changes the tab, and Reset puts the default back. A second setup with the same name is
// a 409 conflict, and once the setups reach the limit the core reports, another save is
// a 409 layout_limit.
func TestNamedDefaultResetAndLimitThroughAPI(t *testing.T) {
	k := installed(t)
	staff := k.ContextFor(coretest.Staff, id, "")
	api := func(method, path string, body any) coretest.Resp {
		return k.NewClient().Do(method, "/m/"+id+"/api/layouts/"+path, body, coretest.ContextHeader, staff)
	}
	var a struct {
		Panels []struct {
			ID     string `json:"id"`
			Hidden bool   `json:"hidden"`
		} `json:"panels"`
		Setups []struct {
			Name    string `json:"name"`
			Default bool   `json:"default"`
		} `json:"setups"`
		SetupLimit int  `json:"setup_limit"`
		CanSave    bool `json:"can_save"`
	}
	read := func(r coretest.Resp) []string {
		a.Panels, a.Setups = nil, nil
		if err := json.Unmarshal([]byte(r.Body), &a); err != nil {
			t.Fatalf("arrangement: %d", r.Code)
		}
		var ids []string
		for _, p := range a.Panels {
			if !p.Hidden {
				ids = append(ids, p.ID)
			}
		}
		return ids
	}
	if r := api("POST", "notes/panels/notes/up", map[string]any{"past": "add"}); r.Code != http.StatusOK {
		t.Fatalf("move: %d", r.Code)
	}
	r := api("POST", "notes/setups", map[string]any{"name": "Daily", "default": true})
	if r.Code != http.StatusOK {
		t.Fatalf("save: %d %s", r.Code, apiCode(r.Body))
	}
	read(r)
	if len(a.Setups) != 1 || a.Setups[0].Name != "Daily" || !a.Setups[0].Default || a.SetupLimit < 2 {
		t.Fatalf("after save: %+v, limit %d", a.Setups, a.SetupLimit)
	}
	if r := api("POST", "notes/setups", map[string]any{"name": "Daily"}); r.Code != http.StatusConflict || !strings.Contains(r.Body, `"conflict"`) {
		t.Fatalf("duplicate name: %d %s", r.Code, apiCode(r.Body))
	}
	if r := api("POST", "notes/panels/add/hide", nil); r.Code != http.StatusOK || !slices.Equal(read(r), []string{"notes"}) {
		t.Fatalf("hide: %d", r.Code)
	}
	if r := api("POST", "notes/reset", nil); r.Code != http.StatusOK || !slices.Equal(read(r), []string{"notes", "add"}) {
		t.Fatalf("reset to the default: %d %v", r.Code, read(r))
	}
	if tab := k.Tab(coretest.Staff, id, "notes", ""); !slices.Equal(panels(tab.Body), []string{"notes", "add"}) {
		t.Fatalf("drawn tab after reset: %v", panels(tab.Body))
	}
	limit := a.SetupLimit
	for i := 1; i < limit; i++ {
		if r := api("POST", "notes/setups", map[string]any{"name": "Setup " + string(rune('A'+i))}); r.Code != http.StatusOK {
			t.Fatalf("save %d of %d: %d %s", i+1, limit, r.Code, apiCode(r.Body))
		}
	}
	if r := api("POST", "notes/setups", map[string]any{"name": "One more"}); r.Code != http.StatusConflict || !strings.Contains(r.Body, `"layout_limit"`) {
		t.Fatalf("past the limit: %d %s", r.Code, apiCode(r.Body))
	}
}

// apiCode is the error code a JSON answer names, for failure messages that must not
// print whole answers.
func apiCode(body string) string {
	var p struct {
		Code string `json:"code"`
	}
	if json.Unmarshal([]byte(body), &p) != nil || p.Code == "" {
		return "no code"
	}
	return p.Code
}

// pathOnly is a redirect address without its query, which can carry a context token.
func pathOnly(loc string) string {
	if i := strings.IndexByte(loc, '?'); i >= 0 {
		return loc[:i]
	}
	return loc
}
