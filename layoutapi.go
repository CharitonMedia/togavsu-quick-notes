package quicknotes

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// Agent endpoints for the tab's layout. Each thing the setup bar and the Customize
// buttons do is also a JSON call under /api/layouts/{page}, listed in openapi.json, so
// an agent can read and change how the viewer arranged the tab. The module checks that
// the page is one the manifest declares, then makes the call to the core as the viewer.
// The core keeps the layout and decides who may do what: only admins set a role's
// starting layout.

// layoutPages are the layout_pages ids the endpoints accept.
var layoutPages = map[string]bool{tabLayout: true}

// errBadOp is a panel change that isn't one of layoutOps. The core is not called.
var errBadOp = errors.New("op is hide, show, up, down, side, or main")

// layoutOps are the panel changes a call may name.
var layoutOps = map[string]bool{modulekit.PanelHide: true, modulekit.PanelShow: true, modulekit.PanelUp: true,
	modulekit.PanelDown: true, modulekit.PanelSide: true, modulekit.PanelMain: true}

// layoutCall is one layout endpoint: it reads the call's body into in (nil for none),
// then asks the core.
type layoutCall struct {
	in func() any
	do func(r *http.Request, lc modulekit.LayoutClient, tok, page string, in any) (modulekit.LayoutArrangement, error)
}

// layoutAPI serves one layout endpoint: it checks the viewer, the page, and the body,
// makes the core call, and answers the arrangement or a refusal.
func (s *Server) layoutAPI(c layoutCall) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if contextToken(r) != "" && (strings.TrimSpace(s.c.Core) == "" || strings.TrimSpace(s.c.Token) == "") {
			// No core to call: say so, the way a page says it can't load.
			layoutRefuse(w, "unavailable")
			return
		}
		v, ok := s.start(w, r)
		if !ok {
			return
		}
		page := r.PathValue("page")
		if !layoutPages[page] {
			layoutRefuse(w, "not_found")
			return
		}
		var in any
		if c.in != nil {
			in = c.in()
			dec := json.NewDecoder(r.Body)
			if err := dec.Decode(in); err != nil && !errors.Is(err, io.EOF) {
				layoutRefuse(w, "invalid")
				return
			}
			// One JSON value only: content after it is refused, not ignored.
			if _, err := dec.Token(); !errors.Is(err, io.EOF) {
				layoutRefuse(w, "invalid")
				return
			}
		}
		a, err := c.do(r, s.layoutClientFor(r), v.Token, page, in)
		if errors.Is(err, errBadOp) {
			layoutRefuse(w, "invalid")
			return
		}
		if err != nil {
			layoutRefuse(w, layoutCode(err))
			return
		}
		if a.Page == "" {
			// The core made the change and answered no arrangement; pass that on.
			writeJSON(w, http.StatusOK, map[string]bool{"acknowledged": true})
			return
		}
		writeJSON(w, http.StatusOK, a)
	}
}

// layoutStatus is the status each layout refusal answers with.
var layoutStatus = map[string]int{"invalid": http.StatusBadRequest, "unauthorized": http.StatusUnauthorized,
	"forbidden": http.StatusForbidden, "not_found": http.StatusNotFound, "layout_limit": http.StatusConflict,
	"conflict": http.StatusConflict, "idempotency_conflict": http.StatusConflict, "scope_denied": http.StatusForbidden,
	"unavailable": http.StatusBadGateway}

func layoutRefuse(w http.ResponseWriter, code string) {
	writeJSON(w, layoutStatus[code], map[string]string{"code": code, "message": messages[code]})
}

// layoutCode turns the core's refusal into one of the codes above.
func layoutCode(err error) string {
	switch modulekit.Code(err) {
	case "validation", "validation_failed":
		return "invalid"
	case "unauthenticated", "unauthorized":
		return "unauthorized"
	case "forbidden":
		return "forbidden"
	case "not_found":
		return "not_found"
	case "layout_limit":
		return "layout_limit"
	case "conflict":
		return "conflict"
	case "idempotency_conflict":
		return "idempotency_conflict"
	case "scope_denied":
		return "scope_denied"
	default:
		return "unavailable"
	}
}

// layoutClientFor is the layout client for one agent call: it passes the caller's
// Idempotency-Key on to the core, so a retried call is made once.
func (s *Server) layoutClientFor(r *http.Request) modulekit.LayoutClient {
	lc := s.layoutClient()
	key := r.Header.Get(idempotencyHeader)
	if key == "" {
		return lc
	}
	base := lc.HTTP
	if base == nil {
		base = http.DefaultClient
	}
	c := *base
	c.Transport = keyTransport{next: c.Transport, key: key}
	lc.HTTP = &c
	return lc
}

// idempotencyHeader is the header that makes a write safe to retry.
const idempotencyHeader = "Idempotency-Key"

// keyTransport adds one Idempotency-Key to the requests it sends.
type keyTransport struct {
	next http.RoundTripper
	key  string
}

func (t keyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	next := t.next
	if next == nil {
		next = http.DefaultTransport
	}
	r = r.Clone(r.Context())
	r.Header.Set(idempotencyHeader, t.key)
	return next.RoundTrip(r)
}

// Bodies the layout endpoints read. Every field may be left out.
type (
	pastBody struct {
		Past string `json:"past"`
	}
	saveBody struct {
		Name    string `json:"name"`
		Default bool   `json:"default"`
	}
	nameBody struct {
		Name string `json:"name"`
	}
	resetBody struct {
		SetupID string `json:"setup_id"`
	}
	roleBody struct {
		Role string `json:"role"`
	}
)

func setupID(r *http.Request) modulekit.ID { return modulekit.ID(r.PathValue("setup_id")) }

var (
	getLayout = layoutCall{do: func(r *http.Request, lc modulekit.LayoutClient, tok, page string, _ any) (modulekit.LayoutArrangement, error) {
		return lc.Arrangement(r.Context(), tok, page)
	}}
	changeLayoutPanel = layoutCall{in: func() any { return &pastBody{} }, do: func(r *http.Request, lc modulekit.LayoutClient, tok, page string, in any) (modulekit.LayoutArrangement, error) {
		op := r.PathValue("op")
		if !layoutOps[op] {
			return modulekit.LayoutArrangement{}, errBadOp
		}
		return lc.PanelOp(r.Context(), tok, page, r.PathValue("panel"), op, in.(*pastBody).Past)
	}}
	saveLayoutSetup = layoutCall{in: func() any { return &saveBody{} }, do: func(r *http.Request, lc modulekit.LayoutClient, tok, page string, in any) (modulekit.LayoutArrangement, error) {
		b := in.(*saveBody)
		return lc.SaveSetup(r.Context(), tok, page, strings.TrimSpace(b.Name), b.Default)
	}}
	applyLayoutSetup = layoutCall{do: func(r *http.Request, lc modulekit.LayoutClient, tok, page string, _ any) (modulekit.LayoutArrangement, error) {
		return lc.ApplySetup(r.Context(), tok, page, setupID(r))
	}}
	defaultLayoutSetup = layoutCall{do: func(r *http.Request, lc modulekit.LayoutClient, tok, page string, _ any) (modulekit.LayoutArrangement, error) {
		return lc.DefaultSetup(r.Context(), tok, page, setupID(r))
	}}
	renameLayoutSetup = layoutCall{in: func() any { return &nameBody{} }, do: func(r *http.Request, lc modulekit.LayoutClient, tok, page string, in any) (modulekit.LayoutArrangement, error) {
		return lc.RenameSetup(r.Context(), tok, page, strings.TrimSpace(in.(*nameBody).Name), setupID(r))
	}}
	overwriteLayoutSetup = layoutCall{do: func(r *http.Request, lc modulekit.LayoutClient, tok, page string, _ any) (modulekit.LayoutArrangement, error) {
		return lc.OverwriteSetup(r.Context(), tok, page, setupID(r))
	}}
	deleteLayoutSetup = layoutCall{do: func(r *http.Request, lc modulekit.LayoutClient, tok, page string, _ any) (modulekit.LayoutArrangement, error) {
		return lc.DeleteSetup(r.Context(), tok, page, setupID(r))
	}}
	resetLayout = layoutCall{in: func() any { return &resetBody{} }, do: func(r *http.Request, lc modulekit.LayoutClient, tok, page string, in any) (modulekit.LayoutArrangement, error) {
		return lc.Reset(r.Context(), tok, page, modulekit.ID(in.(*resetBody).SetupID))
	}}
	setRoleLayout = layoutCall{in: func() any { return &roleBody{} }, do: func(r *http.Request, lc modulekit.LayoutClient, tok, page string, in any) (modulekit.LayoutArrangement, error) {
		return lc.SetRoleLayout(r.Context(), tok, page, in.(*roleBody).Role)
	}}
)
