package quicknotes

import (
	"net/http"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// Screen layout: each person arranges the Quick Notes tab for themselves. The manifest's
// layout_pages lists the tab's panels in their standard order. The core keeps each
// person's arrangement and saved setups; the page draws the panels in that order with
// the kit's setup bar and Customize buttons, which post to the kit's form handler.
// See docs/modules/LAYOUTS.md in the core.

// tabLayout is the layout_pages id of the Quick Notes tab.
const tabLayout = "notes"

func (s *Server) layoutClient() modulekit.LayoutClient {
	return modulekit.LayoutClient{Core: s.c.Core, Token: s.c.Token, Module: ID, HTTP: s.c.HTTP}
}

// layout reads how the viewer arranged the tab. live is false when the core can't
// answer; the tab then draws the panels in the manifest's order, with no setup bar.
func (s *Server) layout(r *http.Request) (v modulekit.LayoutView, live bool) {
	v, err := modulekit.LayoutViewFor(r, s.layoutClient(), tabLayout, Prefix+"/layout")
	if err != nil {
		return modulekit.LayoutView{Arrangement: standardLayout}, false
	}
	// The forms carry the frame's CSRF token, like the note forms do.
	v.CSRF = r.Header.Get(modulekit.FrameSessionCSRFHeader)
	return v, true
}

// standardLayout is the tab as the manifest declares it. Keep it the same as the
// manifest's layout_pages; a test checks that it is.
var standardLayout = modulekit.LayoutArrangement{Panels: []modulekit.LayoutPanel{
	{ID: "add", Title: "Add a note", Column: "main"},
	{ID: "notes", Title: "Your notes", Column: "main", Order: one},
}}

// layoutForms takes the setup bar's and Customize buttons' posts. Only a person who may
// open the tab may arrange it.
func (s *Server) layoutForms(w http.ResponseWriter, r *http.Request) {
	if v, err := s.viewer(r); err != nil || !v.staff() {
		http.NotFound(w, r)
		return
	}
	modulekit.LayoutFormHandler(s.layoutClient()).ServeHTTP(w, r)
}
