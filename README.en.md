# 🔗 DWZ ShortURL

English | [简体中文](README.md)

[![test-gate](https://github.com/motao123/dwz-shorturl/actions/workflows/test-gate.yml/badge.svg?branch=master)](https://github.com/motao123/dwz-shorturl/actions/workflows/test-gate.yml)
[![release](https://img.shields.io/github/v/release/motao123/dwz-shorturl?display_name=tag&logo=github)](https://github.com/motao123/dwz-shorturl/releases)
![Go 1.26+](https://img.shields.io/badge/Go-1.26%2B-00ADD8?logo=go&logoColor=white)
![Vue 3](https://img.shields.io/badge/Vue-3-42B883?logo=vue.js&logoColor=white)
![Docker amd64 / arm64](https://img.shields.io/badge/Docker-linux%2Famd64%20%7C%20arm64-2496ED?logo=docker&logoColor=white)
[![License: MIT](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)

**Website**: [Product site](https://1.xk7.cn/site/) · **Read-only demo**: [admin demo](https://1.xk7.cn/admin/login) (user `demo` / password `DwzDemo#2026`) · **Docs**: [Product strategy](PRODUCT-STRATEGY.md) · [Roadmap](ROADMAP.md) · [Operations runbook](OPERATIONS-RUNBOOK.md) · [Release process](RELEASE-PROCESS.md)

> **Try before you deploy**: sign in to the [read-only admin demo](https://1.xk7.cn/admin/login) (user `demo` / password `DwzDemo#2026`) to explore the dashboard, short links, analytics, domains, API keys and webhooks. The demo uses sample data only and every write operation is disabled. You can also open the [public homepage](https://1.xk7.cn/); screenshots are in [Screenshots](#screenshots), and the three-minute tour is under [A three-minute tour](#2-a-three-minute-tour).

**A self-hosted campaign short-link and conversion analytics platform for operations and marketing teams.**

Turn campaign, SMS and offline-material URLs into manageable, targetable, measurable short links: a single Go binary + Vue admin console and member center + MySQL/Redis, deployable with one Docker Compose command.

> More than a URL shortener: conditional redirects, weighted A/B splits, conversion attribution, realtime analytics, link-in-bio pages, team workspaces, enterprise SSO, webhooks and an open API are built in — with all your data kept on your own server.

**Contents**: [Why DWZ](#why-dwz-shorturl) · [Product direction and non-goals](#product-direction-and-non-goals) · [Features](#feature-overview) · [Screenshots](#screenshots) · [Quick start](#quick-start) · [Deployment](#deployment) · [Upgrading](#upgrading-and-migrations) · [Backup](#backup-and-monitoring) · [Migration](#migrating-from-other-platforms) · [Architecture](#architecture) · [API](#api-and-integrations) · [Member center](#member-center-and-visitor-features) · [FAQ](#faq) · [Contributing](#contributing) · [Links](#links)

## Why DWZ ShortURL

- **Easy to deploy**: prebuilt multi-arch images (`linux/amd64` / `linux/arm64`), a one-liner script or `docker compose up -d`, plus a Helm chart and source install. The init container creates the database, runs migrations, creates the admin account and downloads GeoIP automatically.
- **One Go stack**: since v1.29 the PHP runtime is gone — short links, redirects, homepage, legacy `.php` compatible entries (`do.php` / `api.php` / `member.php`, etc.), cron jobs and the webhook worker all run in one Go service; the web container is plain Nginx.
- **Powerful redirects**: 1–3 segment custom short codes, extra path forwarding, password protection, start time, expiry, max visits (`1` = one-time), query passthrough, Open Graph previews; conditional rules on device / language / country / visitor IP / query parameters plus **v1.31** OS / browser / weekday / time window / date range / referer host / province / city, and weighted A/B splits; optional **interstitial page with image pixels** (Meta / GA4 / Baidu Tongji / custom image).
- **Growth loop**: conversion events (event name, value, currency, metadata), UTM builder and presets, link-in-bio pages (`/bio/:slug`, with v1.32 accent palette, button styles, social icons, vCard download and a script-free lead form), realtime SSE visits, scheduled email reports, CSV export and a read-only analytics API.
- **AI & collaboration**: an MCP endpoint at `POST /mcp` lets AI assistants create links and read analytics under their API-key scopes; links carry internal notes, a change history and bulk find-and-replace (preview first, single-transaction rollback).
- **Team-ready governance**: isolated workspaces, role-based permissions (RBAC), audit logs, TOTP 2FA with recovery codes, login-device management, high-risk operation step-up, OIDC / SAML single sign-on and SCIM 2.0 user/group provisioning.
- **Security & compliance**: SSRF protection, anti-spoofing `X-Forwarded-For`, rate-limit buckets, bot filtering, three visitor-IP privacy modes (truncate / hash / none), abuse reports with a review workflow, link health checks (observe only, never auto-disable); SMS verification is off by default, uses only the 0654 SMS channel 3 over HTTPS (redirects are not followed), and is bounded by per-phone cooldown, per-phone daily caps and a site-wide daily budget.
- **Developer friendly**: 234 OpenAPI paths (293 operations), bilingual API reference, JS/Python/Go SDKs, a CLI, a persistent webhook delivery queue, Prometheus metrics and a Grafana dashboard.
- **Chinese-first**: complete Simplified Chinese UI and docs with a 简体中文 / English switch; imports from YOURLS / Kutt / Shlink / Bitly files and remote API pull from Shlink / Kutt / Bitly.

**Three core scenarios**:
- **Campaigns**: device / region / language / query-parameter conditional routing with weighted A/B splits, UTM builder, conversion value attribution and start/expiry windows for every campaign link.
- **SMS and offline material**: branded 1–3 segment short codes, custom-coloured QR codes with logos and bulk export, bulk import/export and expiry management for SMS, posters and packaging.
- **Team governance**: isolated workspaces, RBAC roles, OIDC / SAML single sign-on with SCIM 2.0, audit logs, a persistent webhook queue, TOTP 2FA and high-risk operation step-up.

**Who it is for**: operations and marketing teams running campaigns and SMS/ad short links, stores and creators needing QR material, enterprises centralising link governance internally, and developers who want a self-hosted link platform.

## Product direction and non-goals

DWZ ShortURL focuses on **self-hosted campaign short links and conversion analytics for operations and marketing teams**: campaign links → conditional routing / A/B → QR codes and SMS/offline material → conversion events → UTM and review. Team governance (workspaces, RBAC, audit, OIDC / SAML / SCIM, Webhooks, 2FA) is an upgrade package; Bio 2.0 lead capture and MCP / open API are extensions.

**Non-goals for now**: no new modules for the next 90 days; no plugin system; no multi-database support; no expansion of ad-platform conversion postbacks (and no marketing claim of such integration) before an explicit decision. See [PRODUCT-STRATEGY.md](PRODUCT-STRATEGY.md), [ROADMAP.md](ROADMAP.md) and [OPERATIONS-RUNBOOK.md](OPERATIONS-RUNBOOK.md).

## Feature overview

| Area | Highlights |
| --- | --- |
| Short links & redirects | 1–3 segment custom codes (e.g. `promo/2026`), extra path forwarding (`forward_path`), multiple domains, passwords, start time, expiry, max visits, query passthrough, OG/Twitter previews, customisable QR codes (size / colors / error correction / logo, plus v1.31 SVG vector / PDF print / card & poster templates / square·rounded·dot modules) with bulk ZIP export; `/r/:code`, `/<code>` and legacy `.php` entries share the same redirect pipeline; optional interstitial page (countdown + continue, script-free) with image pixel beacons; v1.32 adds searchable internal notes, per-link history and bulk find-and-replace (dry-run preview + single-transaction apply); v1.40 adds **link multi-tags** (workspace tag pool, many-to-many, up to 20 tags per link, create/edit/batch tag/filter by tag, rename & delete tags, tags column in CSV exports); v1.41 adds **per-domain fallback redirects for broken links** (optional targets for unknown/invalid codes, expired links and exhausted visit caps — 302 without counting clicks; disabled, not-started, password-protected and invalid-target gates keep their original error pages, and empty values keep the historical 404/410). |
| Conditional redirects & A/B | Match device (mobile / tablet / desktop), language, country/region, visitor IP or CIDR range, query parameters (`eq` / `ne` / `contains` / `present` / `absent`); v1.31 adds operating system (iOS / Android / HarmonyOS …), browser and in-app browser (WeChat / Weibo / QQ / Alipay / Douyin / Baidu …), weekday / time window (wrap across midnight) / date range, referer host and GeoIP province / city; rules are evaluated in priority order with AND across conditions; each rule redirects to one target or performs a weighted A/B split (deterministic and sticky per visitor); targets are SSRF-checked on save and changes invalidate the redirect cache immediately. |
| Conversions & growth | Conversion events API (event name, value, currency, metadata, URL, referrer), conversion attribution views for members and admins, UTM builder with member/admin presets, custom OG preview images (local upload supported), social preview cards, query passthrough. |
| Analytics | Click details (time, referrer, device, browser, OS, country/region), bot filtering, visitor-IP privacy modes, zero-config GeoIP (country plus province / city), AI assistant referrer detection (ChatGPT / Perplexity / Claude / Doubao / Kimi / DeepSeek …), 7/30/90-day and custom range comparisons, realtime visits (SSE), saved filters and custom reports, CSV export, scheduled email reports, read-only open analytics API, a **public read-only share page** (per-link toggle, `/share/:token` plus JSON API), and **UTM attribution** (v1.39: snapshots the final target's UTM parameters at click time, aggregates clicks and conversions/value-by-currency by source / medium / campaign, and reports untagged and legacy clicks separately). |
| Link-in-bio | Public `/bio/:slug` pages (SSR, script-free): avatar, bio, link cards with click counts, `light` / `dark` / `auto` themes; v1.32 adds 8 whitelisted accent palettes, 3 button shapes, role/company/location/email/phone contact card, 14 social platforms as inline SVG icons, `/bio/:slug/vcard` contact download and a lead-capture form (honeypot + rate limit, leads viewable and CSV-exportable from admin and member consoles); manageable from both the admin console and the member center. |
| Member center | Guest links, my links (copy, edit, QR, click stats, bulk group/renew/delete, v1.40 multi-tag create/edit/batch tag/filter, CSV import/export), three-step import preview, data center, link-in-bio pages, 2FA and recovery codes, login devices, password/email changes, account deletion; v1.33 adds phone + SMS verification-code registration (configurable 0654 SMS channel 3), a registration switch and three modes (email only / email or phone / phone required); v1.34 adds password recovery via registered email or bound phone number. |
| Team & enterprise | Multiple workspaces (short links, domains, API keys, webhooks, audit logs and analytics isolated per workspace), RBAC roles, separate admin/member accounts, audit logs, global search (`Ctrl+K`), notification center, OIDC / SAML SSO, SCIM 2.0, admin 2FA and high-risk operation step-up. |
| Security & governance | Profanity/abuse blocklists, public report page (16-character ticket ID), violation review, URL categories, destination health checks (every 2 hours; flag only, never auto-disable), link disabling, config redaction, rate limiting, CSRF and signed sessions, account lockout; HTTPS-only SMS endpoint with no redirects, unique phone numbers, shared per-phone cooldown/daily caps and a site-wide daily budget (`sms.global_daily_limit`, default 500, 0 = unlimited) for registration and reset codes. |
| Open platform & integrations | OpenAPI 234 paths / 293 operations (`/public/api/v1/*`), scoped API keys and workspace isolation, an **MCP endpoint `/mcp`** (JSON-RPC 2.0, 8 tools: create / list / get / update links, link stats, workspace overview, domains, bio pages) plus `llms.txt`, persistent webhook queue, JS/Python/Go SDKs, CLI, online Try-it, ShareX preset, Chrome/Edge extension, Prometheus `/metrics`, Grafana dashboard and alert rules. |
| Deployment & operations | Docker Compose one-liner/manual install, Helm chart, source install; Go `initdb` auto-creates DB/migrations/GeoIP/admin; AES-256 encrypted backups with checksums, daily backups, restore script and restore drill, forward-only migrations (`-status` / `-dry-run` / `-baseline`). |

## Screenshots

Read-only demo: [admin demo](https://1.xk7.cn/admin/login) (user `demo` / password `DwzDemo#2026`); public site: [1.xk7.cn](https://1.xk7.cn/). Screenshots live under `media/screenshots/`.

| Dashboard | Short links |
| --- | --- |
| ![Dashboard](media/screenshots/dashboard.png) | ![Short links](media/screenshots/short-urls.png) |
| **Workspace members** | **Settings (business domains / bot filtering)** |
| ![Workspace members](media/screenshots/workspace-members.png) | ![Settings](media/screenshots/config-analytics.png) |
| **Analytics** | **Webhook delivery queue** |
| ![Analytics](media/screenshots/stats.png) | ![Webhook queue](media/screenshots/webhook-jobs.png) |

## Read-only online demo

Don't want to deploy first? Sign in to the [read-only admin demo](https://1.xk7.cn/admin/login):

- Username: `demo`
- Password: `DwzDemo#2026`

The demo uses a dedicated "Read-only demo workspace" seeded with four sample short links and synthetic clicks from the last seven days. You can browse the dashboard, short links, analytics, bio pages, domains, API keys, webhooks and workspaces. The `demo_readonly` role only grants read/export permissions, and a backend middleware rejects every write request except logout; the demo cannot see real links, statistics or settings from the default workspace. The boundary and reset procedure are documented in section 8 of [OPERATIONS-RUNBOOK.md](OPERATIONS-RUNBOOK.md). Do not submit real business data or sensitive information in the demo.

## Quick start

### 1. Launch in 60 seconds (prebuilt images)

All you need on the server is Docker Engine and Docker Compose v2 — no Go, Node.js or PHP, and no source checkout:

```bash
# Run in any empty directory; the script downloads compose + .env, generates passwords and starts the stack
bash <(curl -fsSL https://raw.githubusercontent.com/motao123/dwz-shorturl/master/deploy/docker-oneclick.sh) \
  --url=https://s.example.com --tag=v1.41.0
```

The script prints the admin credentials and URL when done. Entry points:

- `/` public homepage (guests can shorten links and view QR codes)
- `/admin/` admin console (credentials from `.env`: `ADMIN_USERNAME` / `ADMIN_PASSWORD`)
- `/member/` member center
- `/health` liveness, `/api.html` / `/api.en.html` Chinese/English API docs

> In a cloned checkout run `bash deploy/docker-oneclick.sh --url=https://your-domain --tag=v1.41.0`. The default tag is `latest`; for production always pin a version with `--tag=vX.Y.Z`.

### 2. A three-minute tour

1. Open `/admin/` and sign in, then create a link under **Short links → New**: paste a URL, optionally set a custom code (1–3 segments, e.g. `promo/2026`), domain, password, expiry and max visits.
2. To route by device/country/language/IP/query parameters or run an A/B test, click the **Conditional rules** icon on the link row, edit rules and save — changes take effect immediately.
3. Generate a QR code from the list (size, colors, error correction level, logo upload, bulk ZIP export), and watch realtime visits, referrers, devices and countries under **Analytics → Click analytics**; **Conversion analytics** shows conversion events and attribution.
4. Visit `/member/`: registered users manage their own links, import/export, data center and `/bio/:slug` pages; guest links created on the homepage can be claimed after signing in.

### 3. Mail and custom domains (optional)

- **Mail**: configure SMTP in **System settings → Mail** and click **Send test email**; changes apply without a restart. `.env` `SMTP_*` variables are also supported (admin settings win). Mail powers email verification, password resets, expiry reminders and abuse-report notifications; asynchronous delivery uses a durable outbox with retry/backoff.
- **Custom domains**: add a domain under **Domains**; DNS and SSL certificate checks run asynchronously. Point the domain's DNS or reverse proxy at this service (see `nginx.example.conf` or `.htaccess`) to select it when creating links.

## Deployment

### Requirements

- 🐳 **Docker Compose (recommended)**: Docker Engine + Docker Compose v2; prebuilt images support `linux/amd64` and `linux/arm64`, no local Go / Node.js / MySQL / Redis needed.
- ☸️ **Kubernetes**: use the bundled Helm chart (`deploy/helm/dwz-shorturl`) against external MySQL 8 and Redis.
- 🧩 **Source / bare metal**: Go 1.26+ (Docker and CI use `1.26.12`), Node.js `>=20 <25` with npm `>=10`, MySQL 8.0, Redis 7, Nginx (or Apache with `mod_proxy` / `mod_rewrite`), `bash` / `mysql` / `mysqldump`. Python 3 + Playwright are only needed for the automated test suites.

### Docker Compose (recommended)

Images are published on GitHub Container Registry: `ghcr.io/motao123/dwz-shorturl-init` / `-backend` / `-web`.

```bash
cp .env.example .env    # set MYSQL_ROOT_PASSWORD / DB_PASSWORD / ADMIN_PASSWORD / REDIS_PASSWORD, PUBLIC_BASE_URL and a stable APP_SECRET_KEY
docker compose -f docker-compose.deploy.yml up -d
docker compose -f docker-compose.deploy.yml logs init
```

- Pin versions with `DWZ_IMAGE_TAG=vX.Y.Z` (or `--tag=vX.Y.Z` for the one-liner); `DWZ_IMAGE_PREFIX` overrides the registry prefix.
- Split-database setup: use `deploy/docker-compose.yml` (`cp deploy/.env.example deploy/.env`, then `docker compose -f deploy/docker-compose.yml up -d`); that template has no auto-init container — prepare both databases and run migrations yourself.
- Forgot admin password: set `RESET_ADMIN_PASSWORD=1` in `.env`, run `docker compose -f docker-compose.deploy.yml up -d --force-recreate init`, then set it back to `0`.
- GeoIP: the init container downloads `ip2region.db` into the `geoip_data` volume on first boot. For air-gapped networks set `GEOIP_DB_URL` to an internal mirror or pre-populate the volume; a failed download does not block startup (country analytics stay empty).

### Kubernetes (Helm chart)

`deploy/helm/dwz-shorturl` deploys the stateless application tier (backend, frontend, one-shot init Job, optional Ingress) against MySQL 8 and Redis inside or outside the cluster:

```bash
helm upgrade --install dwz deploy/helm/dwz-shorturl \
  --namespace dwz --create-namespace \
  --set database.host=mysql.dwz.svc.cluster.local --set database.password='<db-password>' \
  --set redis.host=redis.dwz.svc.cluster.local \
  --set admin.password='<AdminPassword123>' --set appSecretKey="$(openssl rand -hex 32)" \
  --set publicBaseUrl='https://s.example.com' \
  --set ingress.enabled=true --set ingress.host='s.example.com'
```

The chart creates a Secret, two PVCs (`config`, `geoip`), an init Job (Helm hook: migrations + admin creation + GeoIP download), backend/frontend Deployments and Services and an optional Ingress. See [deploy/helm/dwz-shorturl/README.md](deploy/helm/dwz-shorturl/README.md) for all values and caveats (e.g. `ReadWriteMany` storage for multi-node clusters). The initial admin password is stored in the generated Secret — follow the `NOTES` output.

### Source install

1. Prepare MySQL 8 and Redis 7 and create a `utf8mb4` database.
2. Configure the backend and secrets: `cd backend && cp configs/config.example.yaml configs/config.yaml && go run ./cmd/genkeys`; fill in `database`, `public_db` (same name and connection as `database` in single-DB mode), `redis`, `public.base_url`, and paste the generated keys into `jwt.secret` and `jwt.member_secret` (the server refuses to start with placeholders).
3. Optional: after editing `assets/` or `index.html`, run `node ops/build_assets.mjs` from the repository root to rebuild minified assets and sync the embedded Go homepage template and brand CSS.
4. Migrate and create the admin account (from `backend/`):

   ```bash
   go run ./cmd/migrate -all -same-db    # drop -same-db for split databases
   go run ./cmd/createadmin -username=admin -password='Use-A-Strong-Password'
   ```

5. Build the frontend: `cd ../frontend && npm ci && npm run build`; deploy `frontend/dist/` to `/admin/` and `/member/`, place the static files listed in `deploy/manifest.txt` in the site root, and reverse-proxy the homepage, legacy `.php` entries, short links and backend APIs to Go per `nginx.example.conf` (or `.htaccess`). For console-only debugging run `npm run dev` (port `5173`, proxies `/admin/api` to `8080`).
6. Start the backend: `cd ../backend && go run ./cmd/server` (listens on `:8080`, reads `configs/config.yaml`).

## Upgrading and migrations

> ⚠️ Fixed order: **back up → migrate → start the new version**. Only upgrade from release tags; migrations are forward-only and cannot be rolled back.

Back up the database first (single-DB Docker example; source installs can use `deploy/backup.sh`):

```bash
docker compose -f docker-compose.deploy.yml exec -T mysql sh -c 'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" mysqldump --single-transaction --quick --databases "$MYSQL_DATABASE"' > dwz-backup-$(date +%Y%m%d-%H%M%S).sql
```

**Docker Compose upgrade (prebuilt images):**

```bash
# Run in the deployment directory (where docker-compose.deploy.yml lives)
DWZ_IMAGE_TAG=vX.Y.Z docker compose -f docker-compose.deploy.yml up -d --force-recreate init backend frontend
docker compose -f docker-compose.deploy.yml logs init
```

For script deployments use `bash docker-oneclick.sh --tag=vX.Y.Z`. `pull_policy: always` pulls the matching images, `init` re-runs migrations (already-applied ones are skipped) and regenerates config. **Before upgrading, make sure `APP_SECRET_KEY` is pinned in `.env`**: since the secret-preservation fix, when it is omitted, `init` keeps the existing JWT secret from `config.yaml` instead of rotating it; pinning it explicitly is still safest, because changing it invalidates existing sign-in sessions, password-protected links, member TOTP secrets, encrypted notification channels and the alert gateway token. For source-built `docker-compose.yml`, run `git fetch --tags && git checkout vX.Y.Z` then `docker compose up -d --build --force-recreate`.

**Source / bare-metal upgrade:**

```bash
git fetch --tags && git checkout vX.Y.Z
cd backend
go run ./cmd/migrate -status
go run ./cmd/migrate -all -same-db    # drop -same-db for split databases
```

Restart or deploy the new binary afterwards: with systemd configured run `DWZ_SERVER=... DWZ_USER=root DWZ_SSH_KEY=~/.ssh/id_rsa ./deploy.sh` (publishes static files/binary and restarts, does not touch the database); manually, rebuild and restart the backend, rebuild the frontend with `cd frontend && npm ci && npm run build`, and run `node ops/build_assets.mjs` if styles or the homepage template changed.

**One-click legacy migration (optional)**: `ops/one_click_migrate.sh` backs up affected tables, runs migrations and rebuilds static assets; supports `--dry-run`, `--skip-backup`, `--skip-assets` and `--baseline`:

```bash
DWZ_DB_USER=root DWZ_DB_PASS='password' ./ops/one_click_migrate.sh \
  --public-db=<public-db> --admin-db=<admin-db> --dry-run
```

Drop `--dry-run` once satisfied; when database names are omitted the script reads `backend/configs/config.yaml`.

**Migration commands** (run from `backend/`):

| Purpose | Command |
| --- | --- |
| List migrations & status | `go run ./cmd/migrate -status` |
| Preview pending migrations | `go run ./cmd/migrate -dry-run` |
| Apply all (split / single DB) | `go run ./cmd/migrate -all` / `go run ./cmd/migrate -all -same-db` |
| Only one database | `go run ./cmd/migrate -only public` / `-only admin` |
| Baseline an old database (no DDL) | `go run ./cmd/migrate -baseline` |

- When `public_db.dbname` equals `database.dbname` single-DB mode is used automatically; `-baseline` is only for legacy databases lacking `schema_migrations` rows (it skips an empty database); `-config` and `-migrations` select paths when running the binary from another directory.

## Backup and monitoring

- **Automatic backups**: `docker-compose.deploy.yml` embeds a `backup` service (`dwz-backup`) that dumps once on start and then daily into the `backup_data` volume, pruning files older than `BACKUP_KEEP_DAYS` (default 7). The **Monitor** page shows latest backup time, size, count, overdue warnings and mail delivery status.
- **Encryption & off-site copies**: set `BACKUP_ENCRYPTION_KEY` (e.g. `openssl rand -hex 32`) to enable AES-256 encryption with a `.sha256` checksum verified on write; encrypted dumps can safely be synced to object storage or another host. **Keep the key separate from the backups** — losing it makes recovery impossible.
- **Manual backup & restore**: `bash deploy/backup.sh` for manual dumps; source/bare-metal restore with `bash deploy/restore.sh --file /path/xxx.sql.gz` (export the same `BACKUP_ENCRYPTION_KEY` for encrypted dumps; the script backs up the current DB and asks for confirmation first). For Docker, copy the dump out and import it:
  ```bash
  docker compose -f docker-compose.deploy.yml cp backup:/backups/dwz-YYYYMMDD-HHMMSS.sql.gz .
  gunzip -c dwz-YYYYMMDD-HHMMSS.sql.gz | docker compose -f docker-compose.deploy.yml exec -T mysql sh -c 'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" mysql -uroot "$DB_NAME"'
  ```
- **Restore drill**: `bash deploy/restore.sh --check` restores the dump into a temporary database and verifies table counts and key rows, writing `restore_drill.json` (requires a CREATE/DROP-capable account).
- **Monitoring**: `/metrics` exposes click queue, webhook queue, mail outbox, backup and restore-drill freshness metrics; `deploy/prometheus/alert-rules.yml` ships alert rules and `deploy/grafana/dwz-shorturl-dashboard.json` a ready-to-import Grafana dashboard (see [deploy/grafana/README.md](deploy/grafana/README.md)).
- **Notification settings (v1.38)**: configure monitoring alert channels in **Notification Settings** — WeCom / DingTalk / Feishu group bots, Telegram Bot, WxPusher or a custom webhook — with enable switches, edit/delete, per-row tests and **Save & test**. Credentials are AES-256-GCM encrypted at rest and masked as `******` in the UI and audit logs. The local alert gateway (`deploy/monitoring/alert_gateway.py`) pulls enabled channels from the admin API with a derived bearer token and caches them, so `DwzBackendDown` and other alerts can still be delivered while the backend is down or restarting; real external channels require your own webhook/token and an end-to-end test. Verification/password-reset emails remain under **System settings → Mail**.

See [OPERATIONS-RUNBOOK.md](OPERATIONS-RUNBOOK.md) for backup/restore drills, alert routing, the SMS launch checklist and anonymous-link governance.

## Migrating from other platforms

1. **Export**: YOURLS — dump the `yourls_url` table with `mysqldump` / phpMyAdmin (`.sql`) or export CSV; Kutt / Shlink — export JSON or CSV; Bitly — export CSV; other tools — generic `url,title,custom,expire_days` CSV / JSON.
2. **Preview**: open **Short links → Import**, pick the source (YOURLS / Kutt / Shlink / Bitly or generic), paste content or choose a local file (≤ 3 MB, up to 500 rows) and click **Preview**. Nothing is written; each row reports `ok` / `duplicate` (existing link reused) / `error` with the reason. After confirming the import you can download a failed-rows CSV.
3. **Short-code mapping**: the source keyword / slug / Back half becomes the custom code when it matches the DWZ rule (1–3 segments of 3–16 lowercase letters, digits, hyphens or underscores; the first segment must not be a reserved path). An invalid code only falls back to an auto-generated code instead of failing the row. To keep old short URLs working, point the old short domain's DNS / reverse proxy at DWZ (`/<code>` paths are served directly by DWZ).
4. **Remote API pull**: Shlink / Kutt / Bitly can be pulled via **Remote API pull** in the import dialog (public addresses only, up to 500 rows per run); YOURLS uses SQL / CSV file import.
5. **Verify**: use **Link health checks** on **Short links** to sample destination reachability; edit or bulk-adjust links for passthrough, conversion tracking or custom previews.

> Note: since v1.28 custom codes accept 1–3 segments (e.g. `promo/2026`); `admin`, `member`, `api`, `bio`, `assets`, etc. are reserved first segments. Links created by earlier versions keep working unchanged.

## Architecture

![Architecture](media/architecture.svg)

- **Go backend (Gin single binary)**: admin API, member API, public API v1, redirect gateway `/r/<code>`, click queue, webhook worker, cron jobs, `/metrics` and `/health`.
- **Web container (plain Nginx)**: serves the prebuilt Vue admin/member console, API docs and static pages, and reverse-proxies `/`, legacy `.php` entries, `/sitemap.xml`, `/r/<code>`, `/<code>`, `/admin/api`, `/member/api`, `/public/api`, `/scim`, `/bio`, `/conv.js`, `/health` and `/metrics` to the backend.
- **MySQL 8 (single database) + Redis**: short links, partitioned click logs, workspaces, webhook queue, API keys, audit logs, system configs and members; Redis handles short-link caching, rate limits and token revocation; shared volumes store `config.yaml`, GeoIP data and encrypted backups.

**Admin console highlights**: the sidebar is grouped into 5 sections and 15 entries — Workspace, Link operations, Team & compliance, System, Developer. Admins & roles and Analytics (click/conversion tabs) are merged under secondary tabs; API docs remain reachable from API Keys and the command palette. The top-bar **New** menu opens link, bio-page and webhook creation according to permissions; batch actions live in a selection bar and low-frequency row actions in a **More** menu, advanced link filters expand on demand, settings are grouped into five business domains with operations tasks moved to Monitoring, and monitoring alert channels are configured visually under **Notification Settings**. Also includes `Ctrl+K` global search (permission-filtered across links, members, domains and report tickets), a notification center (pending violations, expiring certificates, failed deliveries, unverified members, expired/broken links), account security (login devices, self-service TOTP, high-risk step-up), workspace switching, webhook delivery queue with manual retry, notification channels with test sends, UTM attribution and conversion review, trust & privacy settings, conditional rule editor, realtime visits (SSE), online Try-it, saved filters/custom reports, and full-view English switching.

**Conditional rule details** (`GET/PUT /admin/api/short-urls/:id/rules`): conditions support device, language (`Accept-Language` prefix), country/region (ISO alpha-2; ip2region ships with Docker deployments), visitor IP/CIDR and query parameters (`eq` / `ne` / `contains` / `present` / `absent`); v1.31 adds operating system, browser / in-app browser, weekday, time window (may wrap across midnight), date range, referer host (suffix match) and province / city (administrative suffixes ignored); conditions are ANDed and rules are evaluated by priority. Actions redirect to a fixed URL or perform a weighted A/B split (`crc32(uid|visitor IP)` deterministic and sticky). `/r/:code`, `/<code>` and the legacy `do.php` entry share one evaluator implementation.

**Marketing loop additions (v1.31)**: a link can opt into an **interstitial page** (`interstitial_enabled` / title / message / 1–30 second countdown) so human visitors see a script-free branded countdown page before the redirect while bots still get a direct 302; up to 10 image pixel beacons can be attached (Meta Pixel / Google Analytics / Baidu Tongji / custom image URL). Any link can also enable a **public read-only statistics share** (`POST/DELETE /admin/api/short-urls/:id/public-stats`); `/share/:token` and `GET /public/api/v1/stats/share/:token` expose sanitised statistics only and stop working as soon as it is disabled.

**Enterprise login & directory sync**: OIDC (authorization code + PKCE, discovery/JWKS verification, automatic key rotation, issuer/audience/nonce checks, signed state cookie; callback `${PUBLIC_BASE_URL}/admin/api/auth/oidc/callback`), SAML (HTTP-Redirect / HTTP-POST bindings), SCIM 2.0 (`/scim/v2/Users`, `/scim/v2/Groups`), idempotent account mapping with optional email-domain allowlist and default role.

## API and integrations

- **API docs**: Chinese [api.html](api.html), English [api.en.html](api.en.html), machine-readable contract [openapi.json](openapi.json), plus online **Try it** at the bottom of the API docs page.
- **Public API**: canonical prefix `/public/api/v1/*` (`X-DWZ-API-Version: v1`); the legacy `/public/api/*` prefix stays compatible with deprecation headers. Read-only analytics endpoints live at `/public/api/v1/analytics/{overview,trend,top,countries,provinces,cities,referrer-types,links/:id}` (requires the `analytics.read` scope, scoped to the key's workspace); public shared statistics are served at `/public/api/v1/stats/share/{token}` without an API key.
- **SDKs & CLI**: zero-dependency JS SDK (`sdk/dwz-shorturl.mjs` + `sdk/dwz-shorturl.d.ts`), Python SDK (`sdk/python/dwz_shorturl.py`), Go SDK (`sdk/go`), and CLI `cli/dwz.py`:

  ```bash
  export DWZ_BASE_URL=https://s.example.com
  export DWZ_API_KEY=...
  python3 cli/dwz.py create https://example.com/promo --custom promo/2026
  python3 cli/dwz.py analytics overview
  ```

- **Webhooks**: subscribe to `link.created`, `link.clicked`, `link.updated`, `link.deleted`, `link.expired`, `link.health_broken` and `workspace.member_changed`; events are persisted before delivery by background workers (4 concurrent, up to 4 attempts, 30s / 2m / 10m backoff). The **Webhook delivery queue** shows status and supports manual retries.
- **Desktop & browser integrations**: ShareX preset [integrations/sharex/dwz-shorturl.sxcu](integrations/sharex/dwz-shorturl.sxcu) and Chrome/Edge extension [integrations/browser-extension](integrations/browser-extension).
- **MCP (AI assistants)**: `POST /mcp` is a stateless MCP endpoint speaking JSON-RPC 2.0 over HTTP. It reuses API-key authentication (`X-API-Key` or `Authorization: Bearer`) and per-key rate limits; each tool is checked against the key's scope and scoped to the key's workspace. Point your MCP client at `https://<your-domain>/mcp` with an API key. See [`llms.txt`](llms.txt) for an AI-readable summary.

  ```bash
  curl -s https://s.example.com/mcp -H "X-API-Key: $DWZ_API_KEY" -H 'Content-Type: application/json' \
    -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"create_short_link","arguments":{"long_url":"https://example.com/promo"}}}'
  ```

## Member center and visitor features

- **Registration & login**: usernames 2–32 chars, passwords 8–64 chars with both letters and digits; verification emails are valid for 24 hours and unlock batch generation (a verified phone counts as verified too). Password reset is available from the login page via the registered email or the bound phone number; phone recovery requires SMS to be enabled (v1.34).
- **SMS registration (v1.33)**: configure the 0654 SMS channel-3 account / password / signature under System Settings → SMS service, then pick the registration mode (email only, email or phone, phone required). Disabling "open registration" hides the sign-up tab and refuses registrations. Phone sign-up requires a 6-digit SMS code (5-minute TTL, 60s resend interval, 10 messages per phone per day, burned after 5 wrong tries); a verified phone counts as verified for bulk creation and can also sign in with phone + password. SMS is disabled by default; enabling SMS or choosing phone-only registration requires a complete configuration (HTTPS URL, account, password, signature and a template containing `{code}`). In email-or-phone mode, an unconfigured SMS service leaves phone registration and recovery unavailable while the email path keeps working.
- **Phone password recovery & SMS hardening (v1.34)**: the "Forgot password" flow on the login page supports both email and phone recovery (SMS code + new password). Phone recovery verifies a 6-digit code before setting a new password; on success the old password stops working and all existing sessions for that account are revoked, so the user must sign in again. Registration and reset share the per-phone cooldown, per-phone daily cap and the site-wide daily budget `sms.global_daily_limit` (default 500; `0` = unlimited), while codes are stored separately and are single-use. `sms.api_url` must be HTTPS (HTTP is allowed only for localhost/loopback testing), with no HTTP fallback and no redirect following. The unique phone constraint is added by `add_v134_sms_hardening.sql`.
- **Member center**: overview (quick create, expiry reminders, resend verification), my links (search, edit, QR, click stats, bulk group/renew/delete, CSV import/export), data center (7/30/90-day or custom range, comparison, browser breakdown, CSV export), link-in-bio pages, account settings.
- **Member link options**: max visits (`1` = one-time), start time, title, group, allowed domain, query passthrough, conversion tracking, OG previews (with image upload), conditional redirect rules, UTM parameters and personal presets; imports support preview-before-commit and failed-rows download.
- **2FA & login devices**: enable TOTP by scanning a QR code in account settings; recovery codes are shown once (single use each). Login, password/email changes and account deletion require a TOTP code or recovery code. View and revoke one or all other devices.
- **Guest links**: links created on the homepage while signed out live only in the current browser's **Recent** list; after signing in on the same browser, claim them with one click from the member overview. They cannot be recovered after switching devices or clearing browser data.
- **Report abuse**: use **Report abuse** in the page footer to submit a short link/code, violation type, details and contact info; you receive a 16-character ticket ID to check the review status. Reporter details are never published.

## FAQ

- **A short link does not open?** It may not have reached its start time yet (403), may be expired / disabled / deleted / out of visits (410), may require a password, or the code may be wrong or stopped after a violation review.
- **Password and expiry**: share the password separately with visitors; expired links and links that reach max visits stop working, and extending expiry does not reset the visit counter.
- **Batch features unavailable?** You need to be signed in with a verified email or phone number; resend the verification email or ask an admin to verify/configure SMTP.
- **No emails / forgot password?** Check the spam folder first; use "Forgot password" on the login page with your registered email or bound phone. Email recovery needs SMTP; phone recovery needs SMS. If neither is configured, contact the site admin.
- **No SMS code?** Confirm SMS is enabled, the phone number is correct, and that the 60s resend cooldown, per-phone daily cap and site-wide daily budget are not exhausted. SMS delivery depends on a third-party gateway; retry later or contact the admin, or use email recovery if available.
- **Lost phone or no TOTP code?** Enter any unused recovery code in the code field to sign in, then re-bind or disable 2FA; ask an admin to reset if recovery codes are exhausted.
- **Can expired or disabled links be restored?** Expired/disabled links stop redirecting; non-deleted links can be extended or re-enabled by an admin. Deleted links cannot be restored.
- **Account security & acceptable use**: do not reuse important passwords, keep recovery codes offline and never share passwords/TOTP/recovery codes. Illegal, fraudulent or infringing content is prohibited; violating links are disabled and accounts may be suspended.

## Contributing

Issues and pull requests are welcome. Use the [issue templates](https://github.com/motao123/dwz-shorturl/issues/new/choose) for bug reports and feature requests; report security vulnerabilities privately per [SECURITY.md](SECURITY.md) instead of opening a public issue; UI/UX baseline is documented in [DESIGN.md](DESIGN.md). See [CONTRIBUTING.md](CONTRIBUTING.md) and [RELEASE-PROCESS.md](RELEASE-PROCESS.md) for development, testing and release workflows, and [OPERATIONS-RUNBOOK.md](OPERATIONS-RUNBOOK.md) for day-to-day operations.

**Design partner program**: 10–15 operations / marketing teams, 90 days of co-creation focused on the campaign short link → conditional routing → conversion events → review loop. See [PRODUCT-STRATEGY.md](PRODUCT-STRATEGY.md) for the plan, metrics and open decisions; apply through the feature request template and choose "设计伙伴计划申请（10–15 家 / 90 天）".

```bash
# Backend tests (Go 1.26+)
cd backend && go test ./...

# Frontend tests and build (Node.js >=20 <25)
cd frontend && npm ci && npm test && npm run build
```

CI runs on both GitHub Actions and CNB: Go race tests, coverage ratchet, staticcheck, govulncheck, Helm lint, frontend lint/format/vitest/build, Python SDK tests and Lighthouse. Releases are gated by tags: pushing `vX.Y.Z` first runs the full-stack Compose E2E (25 integration suites + real-browser E2E + Firefox/WebKit smoke + restore drill + k6); an E2E failure produces no images. Only after E2E passes are multi-arch images built and pushed, and only after all three images succeed are `latest` promoted and the GitHub Release created. If the image stage partially fails, some version tags may already be pushed while `latest` is not promoted and the Release is not created (see [RELEASE-PROCESS.md](RELEASE-PROCESS.md) for these boundaries).

## Versioning and releases

Current release: `v1.41.0`. **Releases are published as tags only** — `master` is not a release channel. Upgrade from release tags and follow "back up → migrate → start". The release flow is tag → E2E → images → Release; see [RELEASE-PROCESS.md](RELEASE-PROCESS.md) for gates and rollback and [CHANGELOG.md](CHANGELOG.md) for the complete history.

## Links

📜 [Terms](terms.html) · 🛡️ [Privacy](privacy.html) · 🚨 [Report abuse](report.html) · 🧾 [Changelog](CHANGELOG.md) · 🧭 [Product strategy](PRODUCT-STRATEGY.md) · 🗺️ [Roadmap](ROADMAP.md) · 🛠️ [Operations runbook](OPERATIONS-RUNBOOK.md) · 🚦 [Release process](RELEASE-PROCESS.md) · 🔧 [Contributing](CONTRIBUTING.md) · 🔐 [Security policy](SECURITY.md) · 🌏 [简体中文](README.md) · 🏗️ [Architecture diagram](media/architecture.svg) · ☸️ [Helm chart](deploy/helm/dwz-shorturl/README.md) · 📈 [Grafana dashboard](deploy/grafana/README.md) · 📚 [API docs](api.en.html)

## License

[MIT](LICENSE) © 2026 陌涛 (motao123)
