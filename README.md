# Quick Notes for Togavsu

Quick Notes puts yellow sticky notes on the Togavsu Home page. Each person adds, edits, and deletes their own notes, and nobody else sees them. A note holds up to 500 characters.

It's also the sample module. If you want to build a module for the Togavsu marketplace, copy this repository and change it. It's small on purpose: one widget, one tab, one table, one setting, and three permissions.

Quick Notes makes no internet calls and uses no AI.

## What a firm sees at install

An admin installs **Quick Notes** from **Administrative > Modules and marketplace**. The install screen asks for three permissions:

| Permission | Required | Why |
| --- | --- | --- |
| `firm:read` | yes | Show the time each note was saved in your firm's time zone |
| `layouts:read` | yes | Show each person's arrangement of the Quick Notes tab |
| `layouts:write` | yes | Save each person's changes to how the Quick Notes tab is arranged |

Under that it says the module doesn't connect to the internet. After the admin approves, the **Quick Notes** widget can go on anyone's Home page, and **Quick Notes** shows as a Home tab.

The module card has one setting: **Most notes one person can keep**. It starts at 20.

## The files

| File | What it does |
| --- | --- |
| `package/togavsu-module.yaml` | The manifest. It names the module, its image, its permissions, its widget and tab, its setting, and its help page. The admin reads this on the install screen. |
| `package/migrations/0001_notes.sql` | Makes the `sticky_notes` table in the module's own database schema. |
| `notes.go` | The module's id, version, and web routes. Start reading here. |
| `core.go` | Calls back to Togavsu: who is looking, the firm's time zone, and the `max_notes` setting. |
| `store.go` | Reads and writes notes. Every query names the owner. |
| `web.go` | The widget and tab pages, and the JSON endpoints the forms post to. |
| `layout.go` | Reads how each person arranged the tab, and takes the Customize forms. |
| `layoutapi.go` | The same layout changes as JSON endpoints for agents. |
| `openapi.json` | Describes every JSON endpoint. Togavsu turns each one into a tool an agent can call. |
| `fixed.go` | Fixed numbers, like the 500-character limit. |
| `pages/` | The page template, the stylesheet, and a small script that keeps the page signed in. |
| `cmd/quick-notes/main.go` | The program. `serve` runs the module; `package` builds and signs the package file. |
| `Dockerfile` | Builds the container image. |
| `*_test.go`, `acceptance/` | Tests. The acceptance tests run a real Togavsu core and install the module on it. |
| `.github/workflows/` | `ci.yml` tests every push. `release.yml` builds the image when Chariton Media tags a release. |

## How it works

Togavsu shows the widget and the tab in a frame. The frame's address carries a **context token**. The module sends that token to Togavsu, and Togavsu says who is looking. The module then shows that person's notes and nothing else.

The module never sees passwords, other people's notes, or any client data. It keeps its notes in its own schema through its own database login.

Forms on the page post to the same JSON endpoints an agent uses:

| Method and path | What it does |
| --- | --- |
| `GET /m/quick-notes/api/notes` | List your notes, newest first |
| `POST /m/quick-notes/api/notes` | Add a note: `{"body": "..."}` |
| `PATCH /m/quick-notes/api/notes/{id}` | Change a note: `{"body": "..."}` |
| `DELETE /m/quick-notes/api/notes/{id}` | Delete a note |
| `GET /m/quick-notes/api/layouts/notes` | How you arranged the tab (the other layout calls are below) |
| `GET /m/quick-notes/api/openapi.json` | The description of these endpoints |

Send the context token in the `X-Togavsu-Context-Token` header.

Togavsu reads `openapi.json` and turns each endpoint in it into a tool, so a firm's agents can do anything a person can do on the page. When you add a JSON endpoint, add it to `openapi.json` too, with an `operationId` and a `summary`. A test fails if you forget.

## Screens people can arrange

Each person can move, hide, and save the panels of the **Quick Notes** tab. Three parts make that work:

1. The manifest lists the tab under `layout_pages`, with its panels in their standard order (`add`, then `notes`).
2. `layout.go` asks Togavsu for the viewer's arrangement with `modulekit.LayoutViewFor`, and mounts `modulekit.LayoutFormHandler` at `/layout/` for the setup bar and Customize buttons.
3. `pages/page.html` draws the setup bar, then each panel in the viewer's order, each with its Customize buttons.
4. `layoutapi.go` gives agents the same changes as JSON: `GET /m/quick-notes/api/layouts/notes` reads the arrangement, and POST `.../panels/{panel}/{op}`, `.../setups`, `.../setups/{setup_id}/apply`, `/default`, `/rename`, `/overwrite`, `.../reset`, and `.../role-layout`, and DELETE `.../setups/{setup_id}`, change it.

The manifest asks for `layouts:read` and `layouts:write`. Without both, Togavsu won't hand back an arrangement.

If Togavsu can't answer, the tab draws the panels in the standard order with no setup bar, so the page always works. The core's `docs/modules/LAYOUTS.md` explains the rest.

## Run the tests

You need Go 1.27 or later. The acceptance tests also need Postgres and a superuser URL:

```sh
go vet ./...
TOGAVSU_TEST_DATABASE_URL=postgres://postgres:pg@127.0.0.1:5432/postgres?sslmode=disable go test ./...
go run github.com/CharitonMedia/togavsu/cmd/togavsu-module check -installable -strict package
docker build -t togavsu-quick-notes .
```

Without the database URL, the acceptance tests skip on your computer and fail in CI.

## Make it your own module

1. Copy this repository to `togavsu-<your id>`. Pick an id of lower-case letters, numbers, and hyphens.
2. In `go.mod`, change the module path to your repository.
3. In `package/togavsu-module.yaml`, change `id`, `name`, `version`, `author`, `homepage`, and `container.image`. Change `ID` and `Version` in `notes.go` to match.
4. Ask only for the permissions you use, and write a plain reason for each one. The admin reads every reason before saying yes. Keep `network: []` if you make no internet calls.
5. Put your tables in `package/migrations/`. Number them `0001_`, `0002_`, and so on. Don't name a table after a Togavsu record, like `notes` or `matters`; the install check refuses it. Never change a migration after you ship it. Add a new one instead.
6. Change the pages in `pages/` and the routes in `notes.go`. Keep the `context` and `csrf` hidden fields in every form. Give every action on a page a JSON endpoint, and list each one in `openapi.json`. Change the `servers` address in `openapi.json` to `/m/<your id>`.
7. If a firm might want a different number, make it a setting in the manifest. The kit's source check refuses bare numbers in Go code, so spell fixed ones in `fixed.go`.
8. Run the tests and the package check above until they pass.

The full rules are in the Togavsu module kit guide, `docs/modules/MODULE-KIT.md` in the Togavsu repository.

## Submit it to the marketplace

1. Push your image to a public registry. Put its real `sha256:` digest in `container.digest`. The scanner pulls the image by that digest, so a placeholder fails.
2. Make your signing key once and keep it out of the repository: `openssl rand -base64 32 > signing.key`.
3. Build the signed package file:

   ```sh
   go run ./cmd/quick-notes package -key signing.key -out quick-notes.signed.json
   ```

4. Publish it:

   ```sh
   go run github.com/CharitonMedia/togavsu/cmd/togavsu-module publish -market <marketplace address> \
     -key signing.key -name "Your Name" -email you@example.com -password-file password.txt quick-notes.signed.json
   ```

5. Verify your email from the link the marketplace sends. The upload waits for an automatic scan. A clean scan lists it.

The first author to list an id owns it. A listed version never changes, so ship a fix as a new version.

## License

Quick Notes is free for a firm's own practice. It's under the same terms as Togavsu; see [LICENSE](LICENSE).
