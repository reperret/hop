# AGENTS.md

Shared clipboard and file transfer workspace across devices: texts and files organized by
**space** (account with profile), synced in real time. Single static Go binary + embedded
SQLite + embedded vanilla JS web UI.

Read [docs/SPEC.md](docs/SPEC.md) (what and why, including design decisions) and
[CONTRIBUTING.md](CONTRIBUTING.md) (build, tests, conventions) before making changes.

## Stack

- **Go 1.26**, standard library `net/http` pattern router.
- **SQLite** via `modernc.org/sqlite` (pure Go, no CGO, static binary). Schema **v3** with
  idempotent transactional migrations (`internal/hop/db.go`).
- `golang.org/x/crypto/bcrypt` (**bcrypt**, cost 12 — not Argon2id) and `rsc.io/qr`
  (pairing QR codes). No other runtime dependencies.
- Frontend: HTML + CSS + native ES modules, **zero framework and zero build step**,
  embedded into the binary via `web/embed.go` (explicit file list so `embed.go` itself is
  never served). Self-hosted Manrope font (`web/assets/fonts`, OFL).
  **Bilingual FR/EN** (`web/assets/i18n.js`, persisted in `localStorage` `hop.lang`;
  French is the source language).
- Deployed as a non-root Alpine Docker container (`uid 10001`) behind a reverse proxy that
  terminates **HTTPS** (reference config: `deploy/nginx.conf.example`).

## Repository Layout

| Path | Role |
|---|---|
| `cmd/hop/main.go` | Thin binary entrypoint calling `hop.Run()` |
| `internal/hop/main.go` | Wiring, routes, graceful shutdown |
| `internal/hop/config.go` | `HOP_*` env vars (with legacy `FC_*` fallback) and limits |
| `internal/hop/db.go` | Reference SQLite schema + `migrate()` (transactional, idempotent, `PRAGMA user_version` = **3**; v2 dropped `items.encrypted`, `drop_links.used_bytes`, and postal columns; v3 adds unique `LOWER(email)` index) |
| `internal/hop/http.go` | Bounded JSON reader (**rejects `encrypted` → `400 encryption_removed`**), client IP, security headers, CSRF guard |
| `internal/hop/auth.go` | Spaces, login (slug **or** email), sliding sessions, rate limiter, password change with revocation |
| `internal/hop/account.go` | Profile (first name, last name, email — no postal fields) and avatar |
| `internal/hop/admin.go` | Admin view: spaces, KPIs, live quotas, password reset (revokes all), space deletion (files + avatar) |
| `internal/hop/items.go` | Listing, texts, edit/pin, deletion, download, streaming "download all" ZIP, read limits |
| `internal/hop/upload.go` | Resumable chunked uploads (create, chunk, status, complete) |
| `internal/hop/events.go` | Real-time SSE hub |
| `internal/hop/pair.go` | Two-way QR device pairing + devices list |
| `internal/hop/share.go` | Public links and batches (create, edit without changing URL, revoke, PRG cache) |
| `internal/hop/share_public.go` | Public `/s/` routes: page, text reveal, counted download, batch ZIP |
| `internal/hop/drop.go` | Drop boxes `/d/`: creation, public uploads **filtered by `drop_token` and `space_id`**, live usage = `SUM(items.size)` |
| `internal/hop/invites.go` | One-time admin-only invite codes |
| `internal/hop/api.go` | API tokens, `apiOrSession`, single-request upload (`PUT /api/files/{name}`, link params validated **before** writing) |
| `internal/hop/mail.go` | Email delivery (Brevo or SMTP): one link per recipient, **atomic** daily cap (`reserveMail`/`releaseMail`, `mailMu`) |
| `internal/hop/janitor.go` | Minute cleanup loop (expirations, stale uploads, orphans) |
| `internal/hop/web.go` | Embedded UI handler + content-hash cache-busting version |
| `internal/hop/app_test.go` | Integration tests (including a fake Brevo server) |
| `internal/hop/regression_test.go` | Regression tests (`go test -run TestRegression ./...`) |
| `web/` | `embed.go`, `index.html`, `share.html`, `drop.html`, `api.html`, `sw.js`, `manifest.webmanifest`, `assets/` |
| `tools/check-js.mjs` | ES module syntax and import/export checks for `web/assets/*.js` |
| `tools/check-i18n.mjs` | FR/EN translation coverage across HTML, JS, and server-rendered labels |
| `tools/icons.mjs` | Regenerates PNG app icons from the SVG logo (headless Chrome) |
| `Dockerfile`, `docker-compose.yml`, `deploy/nginx.conf.example` | Deployment artifacts |

## Commands

```bash
go test ./...                       # integration and regression tests
go test -race ./...                 # matches CI (.github/workflows/ci.yml)
go vet ./...
node tools/check-js.mjs             # JS module syntax + imports/exports
node tools/check-i18n.mjs           # FR/EN coverage check
go build ./cmd/hop                  # build static binary
# Run locally (http://127.0.0.1:3008/):
HOP_DATA_DIR=./data HOP_INVITE_CODE=local-invite HOP_COOKIE_SECURE=false HOP_TRUST_PROXY=false go run ./cmd/hop
node tools/icons.mjs                # after editing web/assets/icons/logo.svg
```

## Invariants — Do Not Break

1. **Tenant isolation**: every query on `items`, `sessions`, and `chunks` filters by the
   session's `space_id`, and public `/d/...` routes additionally filter by **`drop_token`**
   (upload, read, delete). Verified by `TestSpaceIsolation`.
2. **Single SQLite connection** (`SetMaxOpenConns(1)`): close every `*sql.Rows` BEFORE
   issuing another query on `db`, otherwise it deadlocks silently. `defer rows.Close()` is
   only safe when nothing else queries the DB later in the same function.
3. **CSRF protection on writes**: `X-FC: 1` header + validated `Origin` (`http.go`),
   except public `/s/` and `/d/` routes and `Bearer` API token requests. Do not enable CORS.
4. **The service worker never caches `api/`, `p/`, `s/`, `d/`, or `api-docs`.**
5. **Files served as `attachment` + CSP `sandbox`**: inline serving is restricted to types
   **sniffed from the bytes** (PNG/JPEG/GIF/WebP, PDF; `raw?inline=1` also allows MP4/WebM,
   audio, and plain text). Never serve SVG or HTML inline. (Keep CSP `sandbox` on PDFs —
   Chrome's PDF viewer works under it.)
6. **Runtime data stays outside any web root** (`HOP_DATA_DIR`, `/data` in Docker).
7. **Never commit secrets**: `.env`, `secrets/`, and `data/` stay ignored.
8. **API tokens are content-only**: opt routes in explicitly via `apiOrSession`; `authed`
   rejects any `Authorization` header. Never expose account, devices, pairing, invites,
   tokens, SSE, or admin routes to API tokens (this keeps the CSRF exemption for `Bearer`
   safe).
9. **Never include a link password in an email** (self-contained links, `mail.go`).
10. **A limited public link never serves the file on GET** (redirects to the page):
    messaging preview bots issue GETs and would burn the link (`share_public.go`). Both
    paths share `setFileHeaders`.
11. **Reject the `encrypted` JSON field** (`400 encryption_removed`, even when `false`):
    do not reintroduce partial E2EE. Confidentiality in transit relies on reverse-proxy HTTPS.
12. **Every schema change = a new versioned migration** in `internal/hop/db.go`
    (`schemaVersion` +1, idempotent `migrateVX(tx)`, transaction managed by `migrate()`)
    plus updating the reference schema. Never edit an already-applied migration. Email
    uniqueness is enforced by the `LOWER(email)` unique index (v3).
13. **Limited downloads consume only on completion**: open the file **before** reserving a
    read, ignore Range headers, count sent bytes (`countingWriter`), and **refund** the
    reserved download if streaming is interrupted — including for batch ZIPs.
14. **Atomic daily email cap**: always go through `reserveMail`/`releaseMail` (`mail.go`,
    `mailMu`), shared by single links and batches; release the slot and delete the link on
    send failure.
15. **`PUT /api/files/{name}` validates `linkMax`/`linkTtl` BEFORE any write**: invalid
    link parameters must never leave orphan files or zero-limit links.
16. **Passwords use bcrypt** (cost 12) with a dummy comparison for unknown accounts.

## Known Gotchas

- **Public page rendered after POST** (`/s/<token>/dl`, `/reveal`) is one path level
  deeper than `/s/<token>`: always use absolute paths via `{{.Base}}` in `share.html`.
- **PRG cache** (`?r=...`): never serve a cached reveal without re-verifying link, item,
  type, expiration, and `reveal_version` (`share_public.go`).
- **Dialogs & toasts**: open dialogs via `openDialog()` (focus the dialog, not the close
  button); render toasts as `popover` so they appear above modal backdrops. Maintain
  `aria-labelledby`, arrow/Home/End keyboard navigation on ARIA tabs, ≥ 44 px tap targets,
  and ≥ 4.5:1 `--faint` contrast in both themes.
- **Share dialog**: never create a link on open — only on explicit click.
- **First run on Windows**: antivirus may scan a freshly built binary for ~20 s before it
  listens.
- **French typography**: non-breaking space before `: ? !` (`&nbsp;` in HTML, `\u00a0` in
  JS/Go). Never insert via GNU `sed` (`\u` breaks the replacement text).
- **Web clipboard**: browsers only accept text and PNG (images are converted on the fly),
  never arbitrary files, and Chrome rejects multi-item writes. Pass a promise into
  `ClipboardItem`: Safari requires calling `write()` synchronously inside the user gesture
  before any `await`.
- **`Origin: null`**: some browsers send it on same-origin POSTs under
  `Referrer-Policy: no-referrer`. Allow it (`X-FC: 1` is still required).
- **Client-side folder ZIP** (`buildStoreZip`, `transfer.js`): incremental CRC32 in 4 MiB
  chunks referencing `Blob` slices — do not buffer the whole ZIP in memory.
- **`web/embed.go`**: uses an explicit `//go:embed` list (never `*`) so `embed.go` itself
  is not embedded or served.
