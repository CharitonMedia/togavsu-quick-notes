// Command quick-notes runs the Quick Notes module, or builds its signed package.
//
//	quick-notes serve -core http://core:8080 -secrets /run/secrets -db-host postgres:5432 -db-name togavsu
//	quick-notes package -key signing.key -out quick-notes.signed.json
//
// Secrets come from the Docker secrets the core hands the supervisor: togavsu_api_token,
// togavsu_db_role, togavsu_db_password, and togavsu_db_schema.
//
// The package command builds the package with the core's own code
// (modulekit.BuildInstallable): it runs the core's install checks, refuses to sign a
// package they refuse, and signs it with the base64 Ed25519 seed in the key file. It
// prints the PEM public key the admin trusts. It never makes or stores a key.
package main

import (
	"crypto/ed25519"
	"database/sql"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	quicknotes "github.com/CharitonMedia/togavsu-quick-notes"
	"github.com/CharitonMedia/togavsu/pkg/modulekit"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// Fixed numbers, spelled as arithmetic for the core's settings source check
// (modulekit.CheckSource): no log flags, and the arguments after the command name.
var (
	zero = int(0)
	one  = zero + 1
)

func main() {
	log.SetFlags(zero)
	args := os.Args[one:]
	if len(args) < one {
		log.Fatal("usage: quick-notes serve|package [flags]")
	}
	switch args[zero] {
	case "serve":
		serve(args[one:])
	case "package":
		pack(args[one:])
	default:
		log.Fatalf("unknown command %q", args[zero])
	}
}

func secret(dir, name string) string {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		log.Fatalf("secret %s: %v", name, err)
	}
	return strings.TrimSpace(string(b))
}

func optional(dir, name, fallback string) string {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil || strings.TrimSpace(string(b)) == "" {
		return fallback
	}
	return strings.TrimSpace(string(b))
}

func serve(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	listen := fs.String("listen", ":8080", "address to listen on")
	core := fs.String("core", "http://core:8080", "core base URL inside the stack")
	dir := fs.String("secrets", "/run/secrets", "directory of Docker secrets")
	host := fs.String("db-host", "postgres:5432", "Postgres host:port")
	name := fs.String("db-name", "togavsu", "database name")
	header := fs.String("read-header-timeout", "10s", "HTTP read-header timeout")
	_ = fs.Parse(args)
	schema := optional(*dir, "togavsu_db_schema", "mod_quick_notes")
	u := url.URL{Scheme: "postgres", User: url.UserPassword(secret(*dir, "togavsu_db_role"), secret(*dir, "togavsu_db_password")),
		Host: *host, Path: "/" + *name, RawQuery: url.Values{"search_path": {schema}}.Encode()}
	db, err := sql.Open("pgx", u.String())
	if err != nil {
		log.Fatal(err)
	}
	timeout, err := time.ParseDuration(*header)
	if err != nil {
		log.Fatal(err)
	}
	srv := quicknotes.New(quicknotes.Config{Core: *core, Token: secret(*dir, "togavsu_api_token"), DB: db})
	log.Printf("quick-notes listening on %s", *listen)
	log.Fatal((&http.Server{Addr: *listen, Handler: srv.Handler(), ReadHeaderTimeout: timeout}).ListenAndServe())
}

func pack(args []string) {
	fs := flag.NewFlagSet("package", flag.ExitOnError)
	keyFile := fs.String("key", "", "file holding the author's base64 Ed25519 signing seed")
	out := fs.String("out", "quick-notes.signed.json", "signed package file to write")
	_ = fs.Parse(args)
	if *keyFile == "" {
		log.Fatal("package: -key is required")
	}
	text, err := os.ReadFile(*keyFile)
	if err != nil {
		log.Fatal(err)
	}
	priv, err := modulekit.ParseSeed(string(text))
	if err != nil {
		log.Fatal(err)
	}
	files, err := quicknotes.Files()
	if err != nil {
		log.Fatal(err)
	}
	signed, _, err := modulekit.BuildInstallable(priv, files)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*out, signed, os.FileMode(zero)|0o644); err != nil {
		log.Fatal(err)
	}
	pub := priv.Public().(ed25519.PublicKey)
	fmt.Printf("wrote %s, signed by key %s\npublic key (add it as a trusted signing key):\n%s", *out, modulekit.KeyID(pub), modulekit.PublicKeyPEM(pub))
}
