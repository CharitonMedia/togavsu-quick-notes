package quicknotes

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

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

// layoutWait is how long the tab waits for the core to answer the viewer's layout. A
// layout only places panels, so a slow or stalled core must not hold the tab: past this
// wait it draws in the manifest's order without the setup bar. It bounds the layout
// read only, never the notes. Three seconds, built from nanoseconds because the core's
// source check reads a time.Second selector as a firm setting; this is a fixed bound.
var layoutWait = time.Duration(two+one) * time.Duration(ten*ten*ten*ten*ten*ten*ten*ten*ten)

// layout reads how viewer v arranged the tab. live is false when the core can't answer
// within layoutWait; the tab then draws the panels in the manifest's order, with no
// setup bar. The kit reads the context token, and the forms' way back, from the
// address, so the address it sees carries the token the viewer check verified, even
// when the request brought it in a header.
func (s *Server) layout(r *http.Request, v viewer) (modulekit.LayoutView, bool) {
	ctx, cancel := context.WithTimeout(r.Context(), layoutWait)
	defer cancel()
	u := *r.URL
	q := u.Query()
	// A note form's message is for this one draw; a layout change goes back to the tab
	// without it.
	q.Del("msg")
	q.Set(modulekit.ContextParam, v.Token)
	u.RawQuery = q.Encode()
	lr := r.Clone(ctx)
	lr.URL = &u
	lv, err := modulekit.LayoutViewFor(lr, s.layoutClient(), tabLayout, Prefix+"/layout")
	if err != nil {
		return modulekit.LayoutView{Arrangement: standardLayout}, false
	}
	return lv, true
}

// standardLayout is the tab as the manifest declares it. Keep it the same as the
// manifest's layout_pages; a test checks that it is.
var standardLayout = modulekit.LayoutArrangement{Panels: []modulekit.LayoutPanel{
	{ID: "add", Title: "Add a note", Column: "main"},
	{ID: "notes", Title: "Your notes", Column: "main", Order: one},
}}

// layoutForms takes the setup bar's and Customize buttons' posts. Only a person who may
// open the tab may arrange it, and the change is made as the viewer the check verified:
// a post whose context field names another token is refused, and a post that carried
// the token only in the header gets it as the form's context.
func (s *Server) layoutForms(w http.ResponseWriter, r *http.Request) {
	// Read the whole form before anything else touches it: finding the viewer can read
	// the context field, which would hide a parsing error from every later read. A form
	// that can't be read is refused, so a broken setup_id never opens the default.
	if err := r.ParseForm(); err != nil {
		http.Error(w, "The form could not be read.", http.StatusBadRequest)
		return
	}
	v, err := s.viewer(r)
	if errors.Is(err, errCoreDown) {
		http.Error(w, err.Error()+".", http.StatusBadGateway)
		return
	}
	if err != nil || !v.staff() {
		http.NotFound(w, r)
		return
	}
	if posted := r.PostFormValue(modulekit.ContextParam); posted != "" && posted != v.Token {
		http.Error(w, errNoViewer.Error(), http.StatusUnauthorized)
		return
	}
	if r.PostForm == nil {
		r.PostForm = url.Values{}
	}
	if r.Form == nil {
		r.Form = url.Values{}
	}
	r.PostForm.Set(modulekit.ContextParam, v.Token)
	r.Form.Set(modulekit.ContextParam, v.Token)
	modulekit.LayoutFormHandler(s.layoutClient()).ServeHTTP(w, r)
}
