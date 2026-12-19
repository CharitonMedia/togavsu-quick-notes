package quicknotes

import (
	"crypto/ed25519"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// The package's own shape, and the core's install checks run through pkg/modulekit.

func files(t *testing.T) map[string][]byte {
	t.Helper()
	f, err := modulekit.ReadDir("package")
	if err != nil {
		t.Fatal(err)
	}
	embedded, err := Files()
	if err != nil {
		t.Fatal(err)
	}
	if len(f) != len(embedded) {
		t.Fatalf("the package directory has %d files and the embedded package %d", len(f), len(embedded))
	}
	for k, v := range f {
		if string(embedded[k]) != string(v) {
			t.Fatalf("embedded %s differs from the package directory", k)
		}
	}
	return f
}

func TestPackageFiles(t *testing.T) {
	var names []string
	for n := range files(t) {
		names = append(names, n)
	}
	sort.Strings(names)
	if got, want := strings.Join(names, " "), "migrations/0001_notes.sql togavsu-module.yaml"; got != want {
		t.Fatalf("package files: %s, want %s", got, want)
	}
}

// The install screen stays short: firm:read for the time zone and the two layout
// permissions, each with its reason, and no internet.
func TestManifestIsSmall(t *testing.T) {
	m, err := modulekit.ParseManifest(files(t)[modulekit.ManifestFile])
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != ID || m.Version != Version {
		t.Fatalf("manifest %s %s, code %s %s", m.ID, m.Version, ID, Version)
	}
	want := []string{"firm:read", "layouts:read", "layouts:write"}
	if len(m.Permissions) != len(want) {
		t.Fatalf("permissions: %+v", m.Permissions)
	}
	for i, p := range m.Permissions {
		if p.Scope != want[i] || !p.IsRequired() || p.Reason == "" {
			t.Fatalf("permission %d: %+v, want %s with a reason", i, p, want[i])
		}
	}
	if m.Network == nil || len(m.Network) != zero || len(modulekit.Network(m)) != zero {
		t.Fatalf("network must be an empty list: %+v", m.Network)
	}
}

// The package passes the core's own install checks, builds, signs, and verifies with a
// throwaway key. An untrusted signer and a changed package are refused.
func TestBuildSignVerify(t *testing.T) {
	f := files(t)
	if refs := modulekit.CheckAll(f); len(refs) != zero {
		t.Fatalf("refused: %v", refs)
	}
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signed, ip, err := modulekit.BuildInstallable(priv, f)
	if err != nil || len(ip.Held) != zero {
		t.Fatalf("build: held %d, %v", len(ip.Held), err)
	}
	v, ms, err := modulekit.VerifyFile(signed, []modulekit.TrustedKey{modulekit.Trust(pub)})
	if err != nil || v.ModuleID != ID || len(ms) != one {
		t.Fatalf("verify: %s %d %v", v.ModuleID, len(ms), err)
	}
	other, _, _ := ed25519.GenerateKey(nil)
	if _, _, err := modulekit.VerifyFile(signed, []modulekit.TrustedKey{modulekit.Trust(other)}); modulekit.Code(err) != modulekit.CodeUnsigned {
		t.Fatalf("untrusted signer: %q %v", modulekit.Code(err), err)
	}
	raw, _ := modulekit.Archive(f)
	f["migrations/0001_notes.sql"] = append([]byte("-- changed\n"), f["migrations/0001_notes.sql"]...)
	tampered, _ := modulekit.Archive(f)
	sig := modulekit.Sign(priv, raw)
	if _, err := modulekit.Verify(tampered, modulekit.Digest(raw), sig, modulekit.KeyID(pub), []modulekit.TrustedKey{modulekit.Trust(pub)}); err == nil {
		t.Fatal("a changed package verified")
	}
}

// The Go source passes the core's settings source check: no environment reads and no
// bare numbers outside a setting.
func TestCheckSource(t *testing.T) {
	if err := modulekit.CheckSource("."); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	src := "package m\n\nimport \"os\"\n\nfunc f() string { return os.Getenv(\"X\") }\n"
	if err := os.WriteFile(filepath.Join(dir, "m.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if modulekit.CheckSource(dir) == nil {
		t.Fatal("the check passed an environment read")
	}
}

// Every path the manifest declares is served: without a context token it answers 401,
// never the mux's 404.
func TestManifestPathsServed(t *testing.T) {
	h := New(Config{}).Handler()
	for _, match := range regexp.MustCompile(`(?m)^\s+path: (/\S*)$`).FindAllStringSubmatch(string(files(t)[modulekit.ManifestFile]), -1) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, match[1], nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("GET %s = %d, want 401", match[1], rec.Code)
		}
	}
}
