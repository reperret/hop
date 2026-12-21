<p align="center">
  <img src="web/assets/icons/logo.svg" width="84" height="84" alt="hop">
</p>

<h1 align="center">hop</h1>

<p align="center">
  <strong>Fast, self-hosted file &amp; text transfers, short links and collaborative drop boxes across your devices.</strong>
</p>

<p align="center">
  English | <a href="README.fr.md">Français</a>
</p>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="MIT License"></a>
  <a href="https://github.com/reperret/hop/actions/workflows/ci.yml"><img src="https://github.com/reperret/hop/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <img src="https://img.shields.io/badge/go-1.26+-00ADD8?logo=go&logoColor=white" alt="Go 1.26+">
  <img src="https://img.shields.io/badge/docker-~25%20MB%20Alpine-2496ED?logo=docker&logoColor=white" alt="Docker ~25 MB">
  <img src="https://img.shields.io/badge/frontend-zero%20build%20ES%20modules-10D8C4" alt="Zero build JS">
  <a href="https://buymeacoffee.com/reperret"><img src="https://img.shields.io/badge/Buy%20Me%20a%20Coffee-reperret-FFDD00?logo=buymeacoffee&logoColor=black" alt="Buy Me a Coffee"></a>
</p>

---

**hop** is a lightweight, single-binary self-hosted workspace combining:
- **Personal device clipboard & file sync** (like PairDrop / LocalSend, over the internet, persisted)
- **1-click public share links** (`/s/...`) with expiry, download limits, passwords, notes, QR codes & email notifications — for single items or multi-file **batches**
- **Collaborative drop boxes (`/d/...`)** so anyone without an account can send you files & notes

Single static Go binary + embedded SQLite + embedded vanilla JS web UI.

## Features

- **Instant notes & files** — paste (`Ctrl+V`) or drag & drop files and entire folders (zipped client-side, incremental CRC32, never buffered in memory), synced in real time via SSE. Edit, rename, pin, search, multi-select.
- **Resumable chunked uploads** — 8 MB chunks, 3 parallel workers, live speed & ETA, batch ZIP download (server-side, streamed).
- **1-click short links (`/s/...`)** — editable settings without changing the URL (expiry, download limit, password, note, QR code, optional email & download notification). Limited downloads are refunded when interrupted; a missing file never consumes a download. Revealed texts use a **re-verified PRG cache**: a revoked or edited link never serves stale content.
- **Collaborative drop boxes (`/d/...`)** — share a link so anyone without an account can drop files or text with a nickname & comment; usage is computed live from the items, per-box capacity, optional password.
- **Accounts with a real profile** — first name, last name, email (unique, case-insensitive) and avatar; sign in with your identifier **or** email. No postal address fields anywhere.
- **QR device pairing, both ways** — connect your phone from your PC, or sign in on a PC by approving a QR code from your already-signed-in phone.
- **Zero-config first launch** — on a fresh instance with no admin/invite configured, the first account created automatically becomes administrator, with a built-in **Admin** dashboard (KPIs, users, disk usage, live quotas, password reset, invites).
- **Full REST API + built-in `/api-docs`** — scriptable with revocable `Bearer` tokens (`PUT /api/files/{name}?share=1`, texts, shares, batches, drop boxes).
- **Clean, modular codebase** — single static Go binary + embedded SQLite + vanilla ES modules (no `node_modules`, no bundler), **EN / FR UI with a persistent language selector**, light & dark themes, accessible (ARIA tabs & dialogs, 44 px touch targets, 4.5:1 contrast), PWA-ready.

## Quick start (Docker Compose)

```yaml
services:
  hop:
    image: ghcr.io/reperret/hop:latest
    restart: unless-stopped
    ports:
      - "127.0.0.1:3008:3008"
    environment:
      HOP_PUBLIC_URL: https://hop.example.com
    volumes:
      - hop_data:/data

volumes:
  hop_data:
```

```bash
docker compose up -d
```

Open `https://hop.example.com` (through your reverse proxy, see below) and create your
administrator account — you're ready to go.

> For local HTTP testing without HTTPS, add `HOP_COOKIE_SECURE: "false"` and
> `HOP_PUBLIC_URL: http://localhost:3008`.

See [`.env.example`](.env.example) for all options (SMTP or Brevo email, short domain
`HOP_SHORT_URL`, `HOP_DEMO=1` public demo mode, quotas, disk reserve). Every `HOP_*`
variable also accepts the legacy `FC_*` prefix.

## Reverse proxy / HTTPS

**HTTPS is required.** hop has **no end-to-end encryption** (the incomplete E2EE was
removed; any JSON request carrying an `encrypted` field is refused with
`400 encryption_removed`). Confidentiality in transit is provided by **TLS terminated at
your reverse proxy**, in front of the app which listens on `127.0.0.1:3008`.

- Set `HOP_PUBLIC_URL` to the public **HTTPS** origin (used for links, emails and Origin
  checks) and keep `HOP_TRUST_PROXY=true` so client IPs (rate limiting) come from
  `X-Real-IP`.
- Reference Nginx configuration: [`deploy/nginx.conf.example`](deploy/nginx.conf.example)
  — HSTS, `client_max_body_size 10m` (8 MB chunks), a dedicated `^~ /api/files/` location
  allowing 4 GB single-request uploads, buffering off (chunks, downloads and SSE
  streamed), long timeouts.
- Adapt server names, certificate paths and upstream to your host.

## Backup & restore

All state lives in the data directory (`HOP_DATA_DIR`, `/data` in the container):
`flashycopy.sqlite` (the database, in WAL mode), `files/` (uploaded blobs, one
subdirectory per space) and `avatars/` (profile pictures).

**Cold backup (simplest, fully consistent)** — stop the service, then copy:

```bash
docker compose stop
cp -a /path/to/data/flashycopy.sqlite* /path/to/backup/   # + -wal/-shm if present
cp -a /path/to/data/files /path/to/data/avatars /path/to/backup/
docker compose start
```

**Hot backup** — the database can be snapshotted while running thanks to SQLite's
`.backup` (consistent even in WAL mode); copy `files/` and `avatars/` as well (ideally as
a filesystem snapshot, or accept a small skew with the database). `sqlite3` is not in the
container image: run it on the host, or through a one-off container:

```bash
docker run --rm -v /path/to/data:/data alpine:3.22 \
  sh -c "apk add -q sqlite && sqlite3 /data/flashycopy.sqlite \".backup '/data/hop-backup.sqlite'\""
```

**Restore** — stop the service, replace the database file and the `files/`/`avatars/`
directories, make sure they are owned by the container user (`uid 10001`, mode `700` on
the data directory), then start again. Schema migrations (current version: **v3**) run
automatically at startup: an older backup is migrated forward, while a database **newer
than the binary** is refused at startup rather than downgraded silently.

## API

Generate a token in **Account menu → API**, and visit `/api-docs` on your instance for
interactive copy-paste examples. Written reference: [`docs/API.md`](docs/API.md).

```bash
curl -T report.pdf \
  -H "Authorization: Bearer $HOP_TOKEN" \
  "https://hop.example.com/api/files/report.pdf?ttl=7d&share=1"
```

## Security

- **bcrypt** password hashing (cost 12), `HttpOnly` / `SameSite=Lax` / `Secure` session cookies
- **No E2EE**: HTTPS via your reverse proxy is mandatory; the legacy `encrypted` field is
  refused (`encryption_removed`)
- Strict **CSP** (`default-src 'self'`), CSRF protection (`X-FC` + `Origin`), per-IP and
  per-target rate limiting
- Files served as `attachment` with CSP `sandbox`; inline previews only for types
  **sniffed from the bytes** (PNG/JPEG/GIF/WebP, PDF)
- Session, API, invite and pairing tokens stored **hashed** (SHA-256); unique
  case-insensitive email; PRG cache re-verified on every read
- Non-root Alpine container (`uid 10001`), secrets as Docker files, data outside any web root

See [SECURITY.md](SECURITY.md) for the full threat model and vulnerability reporting.

## Documentation

- [README.fr.md](README.fr.md) — version française
- [docs/SPEC.md](docs/SPEC.md) — specification: features, SQLite schema v3 & migrations, sharing & PRG cache, drop boxes, mail, security decisions
- [docs/API.md](docs/API.md) — REST API reference
- [SECURITY.md](SECURITY.md) — security policy and threat model
- [CONTRIBUTING.md](CONTRIBUTING.md) — build, tests, code conventions, migrations
- [AGENTS.md](AGENTS.md) — architecture, commands, and invariants for contributors & AI coding agents

## Support

If **hop** saves you time, consider giving it a ⭐ on GitHub or buying me a coffee!

<p>
  <a href="https://buymeacoffee.com/reperret">
    <img src="https://img.shields.io/badge/Buy%20Me%20a%20Coffee-reperret-FFDD00?style=for-the-badge&logo=buymeacoffee&logoColor=black" alt="Buy Me a Coffee">
  </a>
</p>

## License

[MIT](LICENSE)
