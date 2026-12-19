package acceptance

import (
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
