package quicknotes

import (
	"bytes"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// The two pages (widget and tab) and the JSON endpoints. Each person arranges the tab's
// panels (layout.go); the widget is one small block. A form on a page posts to the
// same JSON endpoint an agent uses, with a "return" field naming the page to go back to.

// Refusals the module itself decides. Each code maps to a plain message on the page.
var (
	errEmpty   = errors.New("empty")
	errTooLong = errors.New("too_long")
	errFull    = errors.New("full")
)

var messages = map[string]string{
	"empty":    "Type something first.",
	"too_long": "A note holds up to 500 characters.",
	"full":     "You have the most notes allowed. Delete one to add another.",
	"missing":  "That note is gone. It may have been deleted in another window.",
	"failed":   "Quick Notes couldn't save that. Try again.",
	// Layout refusals (layoutapi.go).
	"invalid":              "That layout change isn't valid. Check the op, page, and body.",
	"unauthorized":         "Open Quick Notes from Togavsu.",
	"forbidden":            "You can't make that layout change.",
	"not_found":            "That screen, panel, or setup wasn't found.",
	"layout_limit":         "You have the most saved setups allowed for this screen. Delete one to save another.",
	"conflict":             "You already have a saved setup with that name. Pick another name.",
	"idempotency_conflict": "That Idempotency-Key was already used for a different layout change.",
	"scope_denied":         "Quick Notes lacks the layout permission this change needs.",
	"unavailable":          "Screen layouts aren't available right now. Try again.",
}

// returnPages are the only pages a form may name in "return".
var returnPages = map[string]string{"widget": "/widget", "notes": "/notes"}

var pages = template.Must(template.New("pages").Funcs(template.FuncMap{
	"prefix": func() string { return Prefix },
	"when":   func(t time.Time, loc *time.Location) string { return t.In(loc).Format("Jan 2, 3:04 PM") },
	// panel pairs the page's data with one panel of the tab for the "panel" template.
	"panel": func(d pageData, p modulekit.LayoutPanel) panelData { return panelData{D: d, P: p} },
}).ParseFS(pagesFS, "pages/*.html"))

type pageData struct {
	Page    string
	Notes   []Note
	Context string
	CSRF    string
	Message string
	Zone    *time.Location
	ZoneSet bool
	Max     int
	// The tab's layout: the viewer's arrangement (Live) or the standard one.
	Layout     modulekit.LayoutView
	Live       bool
	Main, Side []modulekit.LayoutPanel
}

type panelData struct {
	D pageData
	P modulekit.LayoutPanel
}

// page serves the widget or the tab: the viewer's notes, newest first, with forms to
// add, edit, and delete.
func (s *Server) page(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := s.viewer(r)
		if errors.Is(err, errCoreDown) {
			http.Error(w, err.Error()+".", http.StatusBadGateway)
			return
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		if !v.staff() {
			http.NotFound(w, r)
			return
		}
		notes, err := s.notes(r.Context(), v.UserID)
		if err != nil {
			http.Error(w, "Quick Notes can't load your notes right now.", http.StatusInternalServerError)
			return
		}
		zone, set := s.zone(r.Context(), v)
		d := pageData{Page: name, Notes: notes, Context: v.Token, Zone: zone, ZoneSet: set, Max: noteMaxChars,
			// The core hands an authenticated frame GET a CSRF token for this module and
			// session. The forms send it back, so a post with the session cookie passes.
			CSRF:    r.Header.Get(modulekit.FrameSessionCSRFHeader),
			Message: messages[r.URL.Query().Get("msg")]}
		if name == "notes" {
			d.Layout, d.Live = s.layout(r, v)
			d.Main, d.Side = d.Layout.Column("", false), d.Layout.Column("", true)
		}
		var buf bytes.Buffer
		if err := pages.ExecuteTemplate(&buf, "page", d); err != nil {
			http.Error(w, "Quick Notes can't draw this page.", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; form-action 'self'; base-uri 'none'")
		_, _ = w.Write(buf.Bytes())
	}
}

// static serves the one stylesheet and the one script.
func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	name := path.Base(r.PathValue("name"))
	types := map[string]string{"style.css": "text/css; charset=utf-8", "app.js": "text/javascript; charset=utf-8"}
	ctype, ok := types[name]
	b, err := pagesFS.ReadFile("pages/" + name)
	if !ok || err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", ctype)
	_, _ = w.Write(b)
}

// openapi serves openapi.json. It needs no context token: it lists the endpoints and
// holds no notes.
func (s *Server) openapi(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(openapiJSON)
}

// noteBody reads and checks the note text from a form or a JSON body.
func noteBody(r *http.Request) (string, error) {
	var body string
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var in struct {
			Body string `json:"body"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			return "", errEmpty
		}
		body = in.Body
	} else {
		body = r.PostFormValue("body")
	}
	body = strings.TrimSpace(strings.ReplaceAll(body, "\r\n", "\n"))
	switch {
	case body == "":
		return "", errEmpty
	case utf8.RuneCountInString(body) > noteMaxChars:
		return "", errTooLong
	}
	return body, nil
}

// start limits the body, finds the viewer, and refuses anyone who isn't firm staff.
func (s *Server) start(w http.ResponseWriter, r *http.Request) (viewer, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, bodyMaxBytes)
	v, err := s.viewer(r)
	if errors.Is(err, errCoreDown) {
		writeJSON(w, http.StatusBadGateway, map[string]string{"code": "unavailable", "message": err.Error() + "."})
		return v, false
	}
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"code": "unauthorized", "message": err.Error()})
		return v, false
	}
	if !v.staff() {
		writeJSON(w, http.StatusNotFound, map[string]string{"code": "not_found", "message": "not found"})
		return v, false
	}
	return v, true
}

func (s *Server) listNotes(w http.ResponseWriter, r *http.Request) {
	v, ok := s.start(w, r)
	if !ok {
		return
	}
	notes, err := s.notes(r.Context(), v.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "failed", "message": messages["failed"]})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": notes})
}

func (s *Server) addNote(w http.ResponseWriter, r *http.Request) {
	v, ok := s.start(w, r)
	if !ok {
		return
	}
	body, err := noteBody(r)
	if err != nil {
		s.answer(w, r, v, nil, err)
		return
	}
	limit, err := s.maxNotes(r.Context())
	if err != nil {
		s.answer(w, r, v, nil, err)
		return
	}
	n, err := s.insert(r.Context(), v.UserID, body, limit)
	s.answer(w, r, v, &n, err)
}

func (s *Server) editNote(w http.ResponseWriter, r *http.Request) {
	v, ok := s.start(w, r)
	if !ok {
		return
	}
	body, err := noteBody(r)
	if err == nil {
		err = s.update(r.Context(), v.UserID, r.PathValue("id"), body)
	}
	s.answer(w, r, v, nil, err)
}

func (s *Server) deleteNote(w http.ResponseWriter, r *http.Request) {
	v, ok := s.start(w, r)
	if !ok {
		return
	}
	s.answer(w, r, v, nil, s.remove(r.Context(), v.UserID, r.PathValue("id")))
}

// answer ends a write. A form goes back to its page, with a message when the write was
// refused. An agent gets JSON.
func (s *Server) answer(w http.ResponseWriter, r *http.Request, v viewer, n *Note, err error) {
	code, status := "", http.StatusOK
	switch {
	case err == nil && n != nil:
		status = http.StatusCreated
	case err == nil:
		status = http.StatusNoContent
	case errors.Is(err, errEmpty), errors.Is(err, errTooLong):
		code, status = err.Error(), http.StatusUnprocessableEntity
	case errors.Is(err, errFull):
		code, status = err.Error(), http.StatusConflict
	case errors.Is(err, errNoNote):
		code, status = "missing", http.StatusNotFound
	default:
		code, status = "failed", http.StatusInternalServerError
	}
	if back, ok := returnPages[r.PostFormValue("return")]; ok {
		q := url.Values{"context": {v.Token}}
		if code != "" {
			q.Set("msg", code)
		}
		http.Redirect(w, r, Prefix+back+"?"+q.Encode(), http.StatusSeeOther)
		return
	}
	switch {
	case code != "":
		writeJSON(w, status, map[string]string{"code": code, "message": messages[code]})
	case n != nil:
		writeJSON(w, status, n)
	default:
		w.WriteHeader(status)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
