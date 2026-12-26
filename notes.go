// Package quicknotes is the Quick Notes module for Togavsu: sticky notes on the Home
// page. Each signed-in person adds, edits, and deletes their own short notes, and sees
// only their own.
//
// It is also the sample module that authors copy. The module runs in its own container.
// It learns who is looking from the context token the core puts on every frame, keeps its
// notes in its own schema through its own database login, and makes no internet calls.
package quicknotes

import (
	"database/sql"
	"embed"
	"io"
	"io/fs"
	"net/http"
	"time"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// ID is the module id from the manifest.
const ID = "quick-notes"

// Version is the module version from the manifest.
const Version = "1.0.4"

// Prefix is where the core serves the module's pages.
const Prefix = "/m/" + ID

//go:embed package
var packageFS embed.FS

//go:embed pages
var pagesFS embed.FS

// openapiJSON describes every JSON endpoint. The core turns each operation into a tool
// that an agent can call, so a new endpoint goes in this file too.
//
//go:embed openapi.json
var openapiJSON []byte

// Files returns the package files (manifest and migrations) by package path, read the
// way the core's kit reads a package directory.
func Files() (map[string][]byte, error) {
	dir, err := fs.Sub(packageFS, "package")
	if err != nil {
		return nil, err
	}
	return modulekit.Files(dir)
}

// Config is what the container gets: the core's address, its secrets, and its own DB.
type Config struct {
	Core  string
	Token string
	DB    *sql.DB
	HTTP  *http.Client
	Now   func() time.Time
}

// Server is the module's HTTP server.
type Server struct {
	c Config
}

// New returns the server.
func New(c Config) *Server {
	if c.HTTP == nil {
		c.HTTP = http.DefaultClient
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	return &Server{c: c}
}

// Handler serves the pages, the JSON endpoints and their description, the stylesheet, and
// the script.
func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()
	// Pages the core frames: the Home widget and the Home tab.
	m.HandleFunc("GET /widget", s.page("widget"))
	m.HandleFunc("GET /notes", s.page("notes"))
	// JSON endpoints, each one listed in openapi.json. The pages' forms post to the same
	// ones with a "return" field.
	m.HandleFunc("GET /api/openapi.json", s.openapi)
	m.HandleFunc("GET /api/notes", s.listNotes)
	m.HandleFunc("POST /api/notes", s.addNote)
	m.HandleFunc("PATCH /api/notes/{id}", s.editNote)
	m.HandleFunc("DELETE /api/notes/{id}", s.deleteNote)
	// A form can only send GET or POST, so the edit and delete forms post to these.
	// They run the same handlers as PATCH and DELETE above.
	m.HandleFunc("POST /api/notes/{id}", s.editNote)
	m.HandleFunc("POST /api/notes/{id}/delete", s.deleteNote)
	// The tab's layout for agents (layoutapi.go): the same changes the setup bar and the
	// Customize buttons make, as JSON.
	m.HandleFunc("GET /api/layouts/{page}", s.layoutAPI(getLayout))
	m.HandleFunc("POST /api/layouts/{page}/panels/{panel}/{op}", s.layoutAPI(changeLayoutPanel))
	m.HandleFunc("POST /api/layouts/{page}/setups", s.layoutAPI(saveLayoutSetup))
	m.HandleFunc("POST /api/layouts/{page}/setups/{setup_id}/apply", s.layoutAPI(applyLayoutSetup))
	m.HandleFunc("POST /api/layouts/{page}/setups/{setup_id}/default", s.layoutAPI(defaultLayoutSetup))
	m.HandleFunc("POST /api/layouts/{page}/setups/{setup_id}/rename", s.layoutAPI(renameLayoutSetup))
	m.HandleFunc("POST /api/layouts/{page}/setups/{setup_id}/overwrite", s.layoutAPI(overwriteLayoutSetup))
	m.HandleFunc("DELETE /api/layouts/{page}/setups/{setup_id}", s.layoutAPI(deleteLayoutSetup))
	m.HandleFunc("POST /api/layouts/{page}/reset", s.layoutAPI(resetLayout))
	m.HandleFunc("POST /api/layouts/{page}/role-layout", s.layoutAPI(setRoleLayout))
	// The tab's setup bar and Customize buttons post here (layout.go).
	m.HandleFunc("POST /layout/{action}", s.layoutForms)
	m.HandleFunc("GET /static/{name}", s.static)
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	return m
}
