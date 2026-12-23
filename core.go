package quicknotes

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"encoding/json"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// Calls back to the Togavsu core. Every call carries the module's own token. A call made
// for the person on screen also carries their context token, so the core answers only
// what that person may see.

// coreError is a core answer other than 200 or 201.
type coreError struct {
	Status int
	Path   string
}

func (e *coreError) Error() string { return fmt.Sprintf("core %s: %d", e.Path, e.Status) }

func (s *Server) call(ctx context.Context, method, path, contextToken string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(s.c.Core, "/")+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.c.Token)
	if contextToken != "" {
		req.Header.Set(modulekit.ContextHeader, contextToken)
	}
	resp, err := s.c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		_, _ = io.Copy(io.Discard, resp.Body)
		return &coreError{Status: resp.StatusCode, Path: path}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// viewer is the person the context token names.
type viewer struct {
	UserID string
	Roles  []string
	Token  string
}

// staff reports whether the viewer is a firm user. Client sign-ins get no notes.
func (v viewer) staff() bool {
	for _, r := range v.Roles {
		if r == "admin" || r == "attorney" || r == "staff" || r == "accountant" {
			return true
		}
	}
	return false
}

var errNoViewer = errors.New("open Quick Notes from Togavsu")

// errCoreDown is a context-token check the core could not answer: it could not be
// reached, or it failed (5xx). The token may be fine, so the caller is told to try
// again, not to sign in again.
var errCoreDown = errors.New("Quick Notes can't reach Togavsu right now. Try again")

// contextToken reads the frame's context token: the ?context= the core puts on every
// frame, the hidden field in each form, or the header an agent sends.
func contextToken(r *http.Request) string {
	if t := r.URL.Query().Get("context"); t != "" {
		return t
	}
	if t := r.Header.Get(modulekit.ContextHeader); t != "" {
		return t
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		return r.PostFormValue("context")
	}
	return ""
}

// viewer asks the core who the context token belongs to. The core checks that the
// token is real, current, and made for this module.
func (s *Server) viewer(r *http.Request) (viewer, error) {
	tok := contextToken(r)
	if tok == "" {
		return viewer{}, errNoViewer
	}
	var out struct {
		UserID string   `json:"viewer_user_id"`
		Roles  []string `json:"roles"`
	}
	err := s.call(r.Context(), http.MethodPost, "/api/v1/modules/"+ID+"/context-tokens/verify", tok, &out)
	var ce *coreError
	switch {
	case err != nil && (!errors.As(err, &ce) || ce.Status >= http.StatusInternalServerError):
		return viewer{}, errCoreDown
	case err != nil || out.UserID == "":
		return viewer{}, errNoViewer
	}
	return viewer{UserID: out.UserID, Roles: out.Roles, Token: tok}, nil
}

// zone is the firm's time zone, read under the firm:read permission. When the core
// can't answer, times show in UTC and the page says so.
func (s *Server) zone(ctx context.Context, v viewer) (*time.Location, bool) {
	var firm struct {
		TimeZone string `json:"time_zone"`
	}
	if err := s.call(ctx, http.MethodGet, "/api/v1/firm-profile", v.Token, &firm); err != nil || firm.TimeZone == "" {
		return time.UTC, false
	}
	loc, err := time.LoadLocation(firm.TimeZone)
	if err != nil {
		return time.UTC, false
	}
	return loc, true
}

// maxNotes reads the max_notes setting the admin keeps on the module's card.
func (s *Server) maxNotes(ctx context.Context) (int, error) {
	var rows []struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if err := s.call(ctx, http.MethodGet, "/api/v1/modules/"+ID+"/settings", "", &rows); err != nil {
		return zero, err
	}
	for _, row := range rows {
		if row.Key == "max_notes" {
			n, err := strconv.Atoi(strings.TrimSpace(row.Value))
			if err != nil || n < one {
				return zero, errors.New("the max_notes setting is not a whole number above zero")
			}
			return n, nil
		}
	}
	return zero, errors.New("the max_notes setting is missing")
}
