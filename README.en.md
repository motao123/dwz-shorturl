# 🔗 DWZ ShortURL

[English](README.en.md) | [简体中文](README.md)

![Short URL](https://img.shields.io/badge/SHORT_URL-SELF_HOSTED-0B1220?style=for-the-badge&labelColor=0EA5E9)
![Fast](https://img.shields.io/badge/FAST-MILLISECONDS-0B1220?style=for-the-badge&labelColor=14B8A6)
![Secure](https://img.shields.io/badge/SECURE-2FA_%2B_STEP_UP-0B1220?style=for-the-badge&labelColor=0F766E)
![QR](https://img.shields.io/badge/QR_CODE-BRANDED-0B1220?style=for-the-badge&labelColor=1D4ED8)

**⚡ Simple short links · 🔐 Secure sharing · 📊 Measurable reach**

DWZ ShortURL is a self-hosted short link platform with a modern admin console, a member center, team workspaces, a persistent webhook delivery queue, click analytics you can trust, and a fully documented REST API. Since v1.29 it is a single Go stack (all legacy `.php` public URLs are served by Go) plus a Vue 3 console, bundled into ready-to-run container images and backed by MySQL 8 and Redis.

## ✨ Highlights

- **Link management** — custom short codes (1–3 segments of 3–16 chars `[a-z0-9][a-z0-9_-]{2,15}` since v1.28, e.g. `promo/2026`; reserved top-level paths rejected), optional **extra path forwarding** (`forward_path`: `/<code>/extra/path` appends the extra path to the destination), custom domains, passwords, expiry, start time, max visits (one-time links), groups/categories, bulk create/update/delete, CSV/JSON import & export, QR codes (color/background/ECC/center logo), link health checks, guest-link claiming in the member center; members can also use query passthrough, Open Graph previews (with uploads), conversion tracking and conditional redirect rules on their own links (v1.24); member CSV import previews rows before importing and the member console shows conversion attribution for the member's own links (v1.25); members can also manage their own link-in-bio pages and UTM presets, use 7/30/90-day or custom data center ranges with previous-period comparison and export stats as CSV (v1.26).
- **Trustworthy analytics** — clicks trend/top links/countries/referrers/devices/browsers/recent visits and per-link analytics. **Bot filtering is on by default** (crawlers, link previewers, uptime probes, headless browsers and scripted HTTP clients are recorded with `is_bot=1` but never counted or allowed to burn visit caps). **Visitor IP storage is privacy-first**: default `truncate` (IPv4 /24, IPv6 /48), with `full` / `hash` / `none` options. GeoIP country data is downloaded automatically on first boot.
- **Admin & accounts security** — TOTP two-factor auth, high-risk operation step-up verification, login-device sessions, RBAC roles, audit log, encrypted backups with restore drills.
- **Team workspaces** — isolate short links, domains, API keys, webhooks, audit logs and analytics per team/workspace; role-based membership (`owner` / `admin` / `member`); default workspace preserves pre-upgrade data.
- **Conditional redirects & A/B splits** — per-link rules matching device (mobile/tablet/desktop), language (`Accept-Language` prefix), country (ISO alpha-2 via the bundled GeoIP database), visitor IP/CIDR and query parameters (`eq`/`ne`/`contains`/`present`/`absent`), evaluated in priority order (AND across conditions) with either a single target or a sticky weighted A/B split (`crc32(uid|client IP)`). Identical semantics on the Go `/r/:code` and PHP `do.php` redirect paths, pinned by the shared contract suite `tests/contracts/redirect_rules_cases.json`; managed via `GET/PUT /admin/api/short-urls/:id/rules`.
- **Enterprise SSO (OIDC)** — standards-based OIDC Authorization Code + PKCE admin login (discovery + JWKS, RS/PS/ES algorithms, automatic key-rotation refresh, issuer/audience/expiry/nonce checks, `email_verified` required, HMAC-signed state cookie, admin-path-only post-login redirects). Configure Issuer / Client ID / Secret under **System settings → Security & access**; the Redirect URI is `${PUBLIC_BASE_URL}/admin/api/auth/oidc/callback`. Idempotent account mapping: existing `(issuer, subject)` binding → direct login; matching local admin email → linked (refused if bound to another identity); unknown email → optional auto-provisioning with a default role (`viewer` by default); optional allowed-email-domain list.
- **Realtime analytics (SSE)** — the **Statistics** page shows a live *Realtime visits* card fed by `GET /admin/api/stats/stream` (permission `stats.read`, workspace-scoped, auto-reconnect, pause/resume). Human clicks on both the `/r/:code` and legacy `/do.php` redirect paths are published to Redis Pub/Sub channel `dwz:clicks`.
- **SDKs, CLI & Try-it** — zero-dependency **Python SDK** (`sdk/python/dwz_shorturl.py`), **Go SDK** (standalone module `sdk/go`), and a CLI (`cli/dwz.py`: `create`, `batch`, `list`, `get`, `renew`, `delete`, `export`, `import`, `health`, `config get|set|unset|list`, `analytics overview|trend|top|countries|referrers|clicks|link`, `--json`, `DWZ_BASE_URL` / `DWZ_API_KEY`) alongside the JS SDK. The **API docs** page embeds an interactive **Try it** card that calls public API v1 endpoints with your API key and shows the HTTP status plus formatted response.
- **Third-party link importers** — the admin import dialog accepts **Bitly / YOURLS / Kutt / Shlink** exports (CSV or JSON with field aliases and Shlink's nested `shortUrls.data` shape; YOURLS also accepts mysqldump / phpMyAdmin SQL dumps with a local file picker) in addition to generic CSV/JSON, sharing the same validation, dedup, rate limit and per-row error report. API: `POST /admin/api/short-urls/import` with an optional `source` field (`format` can be omitted and is auto-detected, including `sql` for YOURLS dumps).
- **Query passthrough & Open Graph previews** — links accept `forward_query` (the visitor's query string is merged into the final destination; existing destination params win; the legacy `/do.php` entry excludes its routing `uid` param) and `og_title` / `og_description` / `og_image` (image URL is SSRF-validated). When any `og_*` field is set, link-preview crawlers get a 200 HTML preview page with `og:title/description/image/url` and Twitter Card tags (fully escaped), while real browsers still get a 302 and preview fetches never count as clicks or consume visit caps.
- **Growth & operations polish** — built-in **UTM builder** in the link form (`utm_source/medium/campaign/term/content`), a dismissible **getting-started checklist** on the dashboard, **saved filters / custom reports** on the Statistics page (named granularity + date range presets with one-click restore and CSV export), plus a ShareX preset (`integrations/sharex/dwz-shorturl.sxcu`) and a Chrome/Edge Manifest V3 extension (`integrations/browser-extension/`).
- **Console-wide runtime translation** — an English DOM translator backed by the same dictionary covers every admin view (navigation, buttons, table headers, statuses, forms and long helper copy; code/pre blocks untouched) and translates server error messages through the dictionary.
- **Open platform** — versioned public API `/public/api/v1/*` with scoped API keys (permissions, IP allow-lists, rate limits), OpenAPI 3 document (`openapi.json`) + JS SDK (`sdk/dwz-shorturl.mjs`) + Python/Go client artifacts, and a persistent webhook queue (lease + retry + backoff + metrics + alerts).
- **Bilingual console & public site (v1.20)** — 简体中文 / English switch in the admin console (all static view templates covered by the runtime dictionary plus server-message translation; dynamic front-end toasts and long backend copy fall back to Chinese when no dictionary entry exists), the member center, homepage, report / privacy / terms / 404 pages and API docs (a floating `English / 中文` switch backed by the shared dictionary `frontend/src/i18n/public-en.json`). The API reference now has a complete standalone English page (`api.en.html`) that mirrors every section and endpoint of the Chinese `api.html`; the floating language switch navigates between the two companion pages.
- **v1.21 enterprise identity & growth loop** — **SAML 2.0 SSO** (`GET /admin/api/auth/saml/status|metadata|login`, `POST /admin/api/auth/saml/acs`, `security.saml_*` settings; metadata URL or inline XML, auto-generated persistent SP keypair, IdP signature/audience/time/InResponseTo verification, OIDC-style account binding/auto-provisioning, domain allow-list and login-session audit). **SCIM 2.0 provisioning** under `/scim/v2/*` with a static bearer token (`security.scim_enabled` + ≥16-char `security.scim_token`): Users mapped to admin accounts (default role + default workspace, random password) and Groups mapped to permission-less custom roles (`scim_<slug>`) with membership in `user_roles`; filtering (`eq`/`co`), pagination, PUT, PATCH and DELETE supported. **Link-in-bio pages**: admin CRUD under `/admin/api/bio-pages`, server-rendered public `GET /bio/{slug}` (escaped HTML, OG tags, external `assets/bio.css`, light/dark/auto themes, uploaded avatars only, up to 50 links) and click-counting `GET /bio/{slug}/go/{id}`. **Conversion attribution & goal events**: `conv_track` on short links appends a 24-hex `dwz_cid` for human visits (bots excluded) on both Go and PHP redirect paths; destination pages include `/conv.js` and call `dwzTrack(event, { value, currency, url, metadata })` which posts to `POST /public/api/v1/conversions` (CORS preflight, 8KB body cap, IP rate limit, validation, human-click attribution, IP storage policy); admin `GET /admin/api/conversions` and `GET /admin/api/conversions/summary` plus a Conversions console view. The console adds 118 English dictionary entries, 13 SAML/SCIM settings and a fix so `forward_query` / OG fields / `conv_track` are included on link creation. Requires the `add_v121_enterprise_growth.sql` migration and the `/scim/`, `/bio/`, `/conv.js` Nginx proxy locations documented in `nginx.example.conf`.
- **v1.22 final polish** — **SAML HTTP-POST binding fallback**: when IdP metadata only advertises an HTTP-POST `SingleSignOnService`, `GET /admin/api/auth/saml/login` returns a nonce-CSP auto-submitting form page (`form-action` pinned to the IdP origin) instead of failing; over HTTPS the SAML state cookie uses `SameSite=None; Secure` so the IdP's cross-site POST-back to `/acs` carries it. **YOURLS SQL dump import**: `POST /admin/api/short-urls/import` accepts `{"source":"yourls","format":"sql","content":"…"}` with mysqldump / phpMyAdmin dumps of the `yourls_url` table (explicit column lists or the standard order, escapes and `NULL` handled, other tables skipped), auto-detected when `format` is omitted; the import dialog adds the SQL format and a local file picker. **Complete English API reference** at `api.en.html` (verified by CI to mirror all endpoints of `api.html` with no untranslated prose), linked via bidirectional `hreflang` and included in `sitemap.xml`. No database migration is required. **v1.22.1 fix**: `deploy/docker/web/nginx.conf` now has an exact-match `/admin/api/auth/saml/login` location that opts out of the server-level CSP (which blocked the auto-submit script and cross-origin form post), letting Go emit its per-response nonce CSP and `Referrer-Policy: no-referrer`.
- **v1.20 completion features** — Webhook events `member.registered` and `violation.reported` (plus selectable `system.partition_alert` / `system.partition_ok`); public `GET /public/api/v1/analytics/clicks` paginated human click detail; remote API import from Shlink / Kutt / Bitly (`POST /admin/api/short-urls/import-remote`, SSRF-guarded, up to 500 rows); period-over-period comparison, shareable filter links and **scheduled email reports** (daily / weekly / monthly at 09:00, delivered through the durable mail outbox; endpoints under `/admin/api/report-schedules`); CSV export now includes country and referrer-type sections; **local OG image upload** (`POST /admin/api/og-images`, PNG/JPEG/WebP/GIF up to 512 KB, served immutably at `GET /public/og-images/{token}`, orphaned images cleaned daily); workspace UTM presets (`/admin/api/utm-presets`); one-click demo data (`POST /admin/api/demo/seed`, `DELETE /admin/api/demo/cleanup`); GeoIP health probe (`GET /admin/api/system/geoip-check`); **dual-stack contract suite** (`tests/contracts/dual_stack_cases.json`) and an opt-in thin-proxy mode for `do.php` (`$redirect_delegate_url`, enabled by default in Docker as `http://backend:8080`, falling back to local PHP logic when Go is unreachable); CLI `export` / `import` / `health` / `analytics clicks` / local `config`; Prettier and PHPStan (level 5 + baseline) CI gates; iOS Shortcuts guide, Alfred workflow, n8n workflow JSON and Zapier template under `integrations/`.
- **v1.29 Go single-stack (PHP runtime removed)** — every public PHP entry point (`api.php`, `batch.php`, `member.php`, `report.php`, `do.php`, `index.php`, `sitemap.php`, `rum.php`, `stats.php`) and `includes/*` behaviour is now implemented in Go while keeping the historical URLs unchanged. `do.php` shares the `/r/:code` redirect pipeline (password page, unlock cookie, visit caps, conditional rules, query forwarding, OG previews, error pages and click accounting are identical). Member sessions (signed cookie + CSRF + `member_sessions` device rows + JWT `jti`), TOTP/recovery codes, one-time `claim_token`, fixed-window rate-limit buckets and error-code messages follow the old contract; `/` and `/index.php` render the homepage from `system_configs` (SEO, analytics IDs, filing footer), `/sitemap.xml` is generated dynamically, `/rum.php` collects Core Web Vitals and `/stats.php` stays disabled by default behind an optional token (`stats.enabled` / `stats.token` or `DWZ_STATS_*`).
- **Init, migrations and images are Go/nginx only** — `deploy/docker/init.php` became the Go command `backend/cmd/initdb` (wait for MySQL, create DB, write `config.yaml`, download GeoIP, run migrations, create the admin); the init image is plain Alpine + Go binaries. The data-dependent `backend/migrations/php/legacy_schema.php` moved to a Go-native migration (`php/legacy_schema.sql`, with `php/legacy_schema.php` / `legacy_schema.php` recognised as legacy aliases so existing databases do not re-run it). The Web image is plain `nginx:alpine` — no PHP-FPM, supervisord, `config.php` or PHP webhook worker — and Nginx reverse-proxies `/`, the legacy `.php` URLs, `/sitemap.xml`, `/r/*` and all APIs to Go.
- **PHP toolchain removed** — all PHP sources, PHPStan config/baseline, PHP unit tests, `api_proxy.php`, `setup.php` and `config.sample.php` are gone; static asset minification moved from `migrations/build_assets.php` to `ops/build_assets.mjs` (syncs the embedded Go homepage template `web_index.html` and brand CSS, and verifies `assets/*.min.*` versions); GitHub/CNB pipelines drop their PHP stages while keeping the Python SDK tests in a dedicated job; PHP is no longer installed in CI or Docker build stages.
- **Tests & gates** — new Go unit tests cover the legacy front (member register/login/password/email/close, 2FA & recovery codes, CSRF/rate limits, `api.php` validation/dedup, `batch.php`, `report.php` report/lookup/limits, `do.php` redirect & unlock, homepage SEO rendering, sitemap, RUM, stats, `initdb` and the Go-native migration); new `tests/integration/v129_test.py` verifies the single-stack entries, live SEO config rendering, sitemap, RUM, stats, method gates and redirect parity in the full-stack E2E; Go coverage is 51.3% → 54.6%; self-check now inspects the backend `config.yaml` for `jwt.member_secret` and Redis.
- **Upgrade notes** — PHP / `config.php` / `includes/` are no longer needed. Custom Nginx/Apache sites must proxy `/`, the legacy `.php` URLs, `/sitemap.xml`, `/r/`, `/<code>` and the backend APIs to Go per the updated `nginx.example.conf` / `.htaccess`. `/stats.php` remains disabled by default; enable it under `stats:` in `backend/configs/config.yaml` (or `DWZ_STATS_ENABLED=true` + `DWZ_STATS_TOKEN=...`).
- **v1.28 multi-segment short codes, extra path forwarding & cross-browser smoke** — custom codes may now have **1–3 slash-separated segments of 3–16 chars** (`^[a-z0-9][a-z0-9_-]{2,15}(/[a-z0-9][a-z0-9_-]{2,15}){0,2}$`, e.g. `promo/2026`, `sale/2026/launch`; only the first segment is checked against the reserved-path list). A new per-link `forward_path` boolean appends extra path segments after the code to the redirect target (`/promo/2026/report` → `<target>/report`, keeping the target query string; it composes with `forward_query`), with exact codes winning over prefix forwarding and 404 when the flag is off. The migration `add_v128_multiseg_paths.sql` widens `short_urls.uid`, `wjoy_log.uid`, `violation_reviews.uid` and `conversions.uid` to `VARCHAR(64)` and adds `short_urls.forward_path`; admin/member/public APIs and both consoles expose the switch. Browser regression and the real-backend Playwright E2E gain Firefox / WebKit smoke modes (`UI_BROWSER`/`UI_SMOKE`, `E2E_BROWSER`/`E2E_SMOKE`), run in GitHub Actions and CNB alongside the full Chromium suite.
- **v1.27 unified short-code rules, migration guide & fuzz** — custom short codes are now **3–16 characters of lowercase letters, digits, hyphens or underscores** (`^[a-z0-9][a-z0-9_-]{2,15}$`, starting with a letter or digit) instead of the old 6–8 chars `[a-z0-5]`, and reserved top-level paths (`admin`, `member`, `api`, `bio`, `public`, `scim`, `assets`, `media`, `site`, `health`, `metrics`, `includes`, `migrations`, `logs`, `backend`, `frontend`, `deploy`, `docs`, `ops`) are rejected because a link with that code would shadow the app's own route. The rule is enforced identically by the admin / member / public create APIs, import and import preview, PHP `api.php`, the admin and member forms, the public homepage script and browser extension, the CLI / SDK / OpenAPI documents and the Nginx/Apache short-code rewrites; existing 6–8 char codes and historic links keep working (the redirect gate validates the format only) and no database migration is required. README adds a **migrating from YOURLS / Kutt / Shlink / Bitly** guide, and Go fuzz targets now cover short-code validation/generation, conditional-redirect rule evaluation and the third-party import parsers (CSV / JSON / SQL). New `tests/integration/v127_test.py` covers the rule across the admin API, member console, import preview and PHP frontend. **v1.27.1**: quotes the two new Referrer-Policy `map` regex keys in `deploy/docker/web/nginx.conf` (and the short-code `location` regex in `frontend/nginx.conf`) because an unquoted `{2,15}` inside a `map` block made nginx fail with `unexpected "{"` at the start of the v1.27.0 tag E2E run (v1.27.0 is deprecated). **v1.27.2**: updates the invalid-format sample in `php_entry_test.py` from `not-a-short-link` (a valid 16-char code under the new rule, so the report endpoint answers 404 not-found by design) to `not a short link!`, and swaps `abc` for the truly malformed 2-char `ab` in the `do.php` malformed-code list; product behaviour is unchanged from v1.27.1 (v1.27.1 is deprecated in favour of v1.27.2). **v1.27.3**: drops the header row from the admin import preview / import CSV samples in `v127_test.py` (the admin generic CSV importer parses every line as data and does not skip a header — only the member parser skips the template header), which was the only failing check in the v1.27.2 tag E2E; product behaviour is unchanged from v1.27.2 (v1.27.2 is deprecated in favour of v1.27.3).
- **v1.26 member experience alignment** — the member center can now create and manage its own **link-in-bio pages** through `GET/POST /member/api/bio-pages` and `GET/PUT/DELETE /member/api/bio-pages/{id}` (`bio_pages.member_id`): only the signed-in member's pages are visible (other members and missing pages answer 404), admin `/admin/api/bio-pages` only manages workspace pages (`member_id = 0`), slugs remain globally unique, link targets are SSRF-checked and the public `/bio/{slug}` / `/bio/{slug}/go/{id}` routes, views and click counts are shared with admin pages; the "Bio page" tab reuses the shared `BioPagesManager` component. Members can save private **UTM presets** (`GET/POST /member/api/utm-presets`, `PUT/DELETE /member/api/utm-presets/{id}`, cap 100, names scoped to the member with a `(workspace_id, member_id, name)` unique key) and use a collapsible UTM builder that merges parameters into the destination URL before creating a link. The member **data center** gains `days=90`, custom inclusive `from`/`to` ranges (validated, at most 366 days), `previous_clicks` / `change_percent` comparison fields, per-day trend buckets and the browser breakdown, plus `GET /member/api/stats/export` for a UTF-8 BOM CSV (metrics, comparison, trend, Top 10, referrer types / devices / browsers / countries, formula-injection guarded, own links only). Requires the `add_v126_member_extras.sql` migration; no new settings or Nginx changes. **v1.26.1**: updates the stale KPI-card count assertion (3 → 4) in `tests/e2e/real_backend_e2e.py` after the data center gained the change-vs-previous-period card; product behaviour is unchanged from the previous release (which is deprecated in favour of v1.26.1).
- **v1.25 member console completion** — member CSV import is now a three-step wizard: `POST /member/api/links/import/preview` shares the parser (skipping the template header `url,title`), content cap and `batch.max_urls` row cap with the real import without writing anything, reporting per-row `ok` / `duplicate` (existing link or earlier batch row, with `existing_uid` when known) / `error` plus `total_rows` / `processed` / `truncated`; the dialog adds a failed-rows CSV download and "retry failed rows only". New member-scoped `GET /member/api/conversions` and `GET /member/api/conversions/summary` expose conversion events attributed to the member's own links only (filtered by `short_urls.member_id`, same event/uid/keyword/date/pagination filters as the admin endpoints, visitor `ip` / `user_agent` omitted), powering a new Conversions tab in the member console (KPI totals, by-event / by-link summaries and a filterable event table). No database migration is required. **v1.25.1**: fixes two issues in the new `v125_test.py` integration test (retry conversion reporting until the async click queue persists `click_logs`, and treat an omitted `existing_uid` for auto-generated batch rows as empty); product behaviour is unchanged from v1.25.0.
- **v1.24 member growth parity** — the member center now exposes the admin console's growth features for a member's own links: `POST /member/api/links` and `PUT /member/api/links/{id}` accept `forward_query`, `og_title`, `og_description`, `og_image` and `conv_track` (three-state updates: omitted = unchanged, explicit empty string / `false` clears or disables) with the shared admin validation. New `POST /member/api/og-images` uploads PNG/JPEG/WebP/GIF preview images up to 512 KB against a per-member quota of 50 (isolated from the 200-image admin workspace quota; `og_images.member_id` via `add_v124_member_growth.sql`). New `GET/PUT /member/api/links/{id}/rules` lets members manage conditional redirect rules (device / language / country / query-parameter / IP conditions plus weighted A/B splits) for their own links only (other members and missing links answer 404; targets are SSRF-checked; evaluation matches on the Go `/r/:code` and PHP `do.php` paths). The member console gains the passthrough/conversion switches, an expandable Open Graph panel with image upload, growth fields in the edit dialog, and a "Conditional redirect rules" entry reusing the shared rule editor. Also fixes saving uploaded `/public/og-images/<token>` URLs on local/intranet deployments where `PUBLIC_BASE_URL` is a loopback or private host (only exact-base-host own upload URLs skip the generic SSRF host check).
- **v1.23 import wizard & webhook recipes** — the admin file import is now a three-step wizard: fill in content → preview & validate → import result. `POST /admin/api/short-urls/import/preview` shares parsing, the 500-row cap and per-row semantics with the real import without writing anything and returns `ok` / `duplicate` (existing link or intra-batch reuse, with `existing_uid`) / `error` rows; the result step shows the summary and offers a failed-rows CSV download (UTF-8 BOM; row, URL, title, custom code, message). New `integrations/webhooks/` provides the event envelope, `X-Webhook-Signature` verification samples (Node/Python) and a zero-dependency `relay.mjs` forwarding events to Slack / Discord / Feishu / DingTalk / WeCom / ntfy. No database migration is required. **v1.23.1**: fixes a wrong `urllib.cookiejar` reference in the new `v123_test.py` integration test (use `urllib.request.HTTPCookieProcessor`); product behaviour is unchanged from v1.23.0.
- **Operations ready** — Docker Compose one-liner, Helm chart (`deploy/helm/dwz-shorturl`), multi-arch images (`linux/amd64` + `linux/arm64`), Prometheus metrics + alert rules + Grafana dashboard, k6 baseline, encrypted backup/restore drill, anchored migration runner with self-check and drill.

## 📸 Screenshots

| Dashboard | Short links |
|---|---|
| ![Dashboard](media/screenshots/dashboard.png) | ![Short links](media/screenshots/short-urls.png) |
| **Workspace members** | **Analytics privacy settings** |
| ![Workspace members](media/screenshots/workspace-members.png) | ![Analytics settings](media/screenshots/config-analytics.png) |
| **Statistics** | **Webhook delivery queue** |
| ![Statistics](media/screenshots/stats.png) | ![Webhook queue](media/screenshots/webhook-jobs.png) |

## 🏗️ Architecture

![Architecture](media/architecture.svg)

See [media/architecture.svg](media/architecture.svg) for the full diagram. In short:

- **Go backend (Gin)** — admin API, member API, public API v1, redirect gateway `/r/<code>`, click queue, webhook workers, cron tasks, metrics/health.
- **Web container (plain Nginx)** — serves the prebuilt Vue admin/member assets, API docs and static pages, and proxies `/`, the legacy `.php` entries (`index.php`, `do.php`, `api.php`, `batch.php`, `member.php`, `report.php`, `sitemap.php`, `rum.php`, `stats.php`), `/sitemap.xml`, `/r/<code>`, `/<code>`, `/admin/api`, `/member/api`, `/public/api`, `/scim`, `/bio`, `/conv.js`, `/health` and `/metrics` to the Go backend (no PHP since v1.29).
- **MySQL 8** — single database (short links, partitions for `click_logs`, workspaces, webhooks queue, API keys, audit logs, configs, members…). Migrations are applied by the bundled Go migrate tool with anchor ordering; a self-check and an upgrade drill verify every deployment.
- **Redis** — short-link cache (1h TTL + invalidation), fixed-window rate limits, token revocation.
- **Shared volumes** — `config` (`config.yaml` only), `geoip` (`ip2region.db`, auto-downloaded), `backup` (encrypted dumps + drill status).

## 🚀 Quick start (deployment)

### Docker Compose (recommended, prebuilt images)

```bash
# In any empty directory (Docker Engine + Compose v2 only)
bash <(curl -fsSL https://raw.githubusercontent.com/motao123/dwz-shorturl/master/deploy/docker-oneclick.sh) \
  --url=https://s.example.com --tag=v1.29.0
```

The script downloads `docker-compose.deploy.yml` and a `.env` template, generates random DB/Redis/admin passwords and a stable `APP_SECRET_KEY`, pulls the `ghcr.io` images and starts the stack, then prints the admin credentials and URL.

Manual equivalent:

```bash
cp .env.example .env    # set MYSQL_ROOT_PASSWORD / DB_PASSWORD / ADMIN_PASSWORD / REDIS_PASSWORD, PUBLIC_BASE_URL, APP_SECRET_KEY
docker compose -f docker-compose.deploy.yml up -d
docker compose -f docker-compose.deploy.yml logs init
```

- Entry points: `/admin/` (admin console), `/member/` (member center), `/health` (liveness), `/api.html` (Chinese API docs), `/api.en.html` (English API reference).
- Pin versions with `--tag=vX.Y.Z` or `DWZ_IMAGE_TAG=vX.Y.Z`; override the registry prefix with `DWZ_IMAGE_PREFIX`.
- **Images are multi-arch**: `linux/amd64` and `linux/arm64` (works on Apple Silicon, ARM servers, NAS and Raspberry Pi class hosts).
- Mail (optional): configure SMTP in **Admin → System settings → Mail** (or `SMTP_*` env vars). Mail powers verification, password resets, expiry reminders, violation notifications and a durable outbox visible in **Monitor → Mail**.
- Forgot admin password: set `RESET_ADMIN_PASSWORD=1` in `.env`, run `docker compose -f docker-compose.deploy.yml up -d --force-recreate init`, then set it back to `0`.
- GeoIP: the init container downloads `ip2region.db` into the `geoip_data` volume on first boot. Override the URL with `GEOIP_DB_URL` (for air-gapped networks / internal mirror) or pre-populate the volume. Download failure does not block startup; country analytics simply stay empty.

### Kubernetes (Helm chart)

A Helm chart is provided in [`deploy/helm/dwz-shorturl`](deploy/helm/dwz-shorturl/README.md) for the stateless application tier (backend, frontend, one-shot init Job, optional Ingress) against external MySQL 8 and Redis:

```bash
helm upgrade --install dwz deploy/helm/dwz-shorturl \
  --namespace dwz --create-namespace \
  --set database.host=mysql.dwz.svc.cluster.local \
  --set database.password='<db-password>' \
  --set redis.host=redis.dwz.svc.cluster.local \
  --set admin.password='<AdminPassword123>' \
  --set appSecretKey="$(openssl rand -hex 32)" \
  --set publicBaseUrl='https://s.example.com' \
  --set ingress.enabled=true --set ingress.host='s.example.com'
```

The chart creates a Secret, two PVCs (`config`, `geoip`), an init Job (Helm hook: migrations + admin creation + GeoIP download), backend and frontend Deployments/Services and an optional Ingress. See the [chart README](deploy/helm/dwz-shorturl/README.md) for all values and caveats (e.g. `ReadWriteMany` storage for multi-node clusters).

### Source / bare-metal install

1. Prepare MySQL 8 and Redis 7 and create a `utf8mb4` database.
2. Configure the backend and secrets:

   ```bash
   cd backend
   cp configs/config.example.yaml configs/config.yaml
   go run ./cmd/genkeys
   # fill database / public_db (same database name = single-DB mode) / redis / public.base_url
   # and put the generated keys into jwt.secret and jwt.member_secret
   ```

3. Optional: regenerate minified assets and sync the embedded Go homepage template/brand CSS after editing `assets/` or `index.html` with `node ops/build_assets.mjs` from the repository root.
4. Migrate and create the admin account (from `backend/`):

   ```bash
   go run ./cmd/migrate -all -same-db    # drop -same-db for split databases
   go run ./cmd/createadmin -username=admin -password='Use-A-Strong-Password'
   ```

5. Build the frontend: `cd ../frontend && npm ci && npm run build`; deploy `frontend/dist/` to `/admin/` and `/member/`, place the static files listed in `deploy/manifest.txt` in the site root, and reverse-proxy `/`, the legacy `.php` entries, short links and APIs to Go per `nginx.example.conf` (or `.htaccess`).
6. Start the backend: `cd ../backend && go run ./cmd/server` (listens on `:8080`, reads `configs/config.yaml`).

Requirements: Go 1.26+ (Docker/CI use `1.26.12`), Node.js `>=20 <25` + npm `>=10`, MySQL 8.0, Redis 7, Nginx (or Apache with `mod_proxy` / `mod_rewrite`). Python 3 + Playwright are only needed for the automated test suites.

### Upgrade & migrations

> ⚠️ Fixed order: **back up → migrate → start the new version**. Only upgrade from release tags; migrations are forward-only.

```bash
# Docker Compose (prebuilt images)
DWZ_IMAGE_TAG=vX.Y.Z docker compose -f docker-compose.deploy.yml up -d --force-recreate init backend frontend
docker compose -f docker-compose.deploy.yml logs init

# Source
git fetch --tags && git checkout vX.Y.Z
cd backend
go run ./cmd/migrate -status
go run ./cmd/migrate -all -same-db
```

Migration commands (run from `backend/`):

| Purpose | Command |
| --- | --- |
| List migrations & status | `go run ./cmd/migrate -status` |
| Preview pending migrations | `go run ./cmd/migrate -dry-run` |
| Apply all (split / single DB) | `go run ./cmd/migrate -all` / `go run ./cmd/migrate -all -same-db` |
| Only one database | `go run ./cmd/migrate -only public` / `-only admin` |
| Baseline an old database (no DDL) | `go run ./cmd/migrate -baseline` |

### Backup, restore & monitoring

- **Docker Compose** embeds a `backup` service (`dwz-backup`): one immediate dump, then a daily `mysqldump` to `dwz-<time>.sql.gz` (or `.sql.gz.enc` + `.sha256` when `BACKUP_ENCRYPTION_KEY` is set) in the `backup_data` volume, pruned by `BACKUP_KEEP_DAYS` (default 7). The monitor page shows latest backup age/size/count and restore-drill status.
- **Encrypted & off-site**: set `BACKUP_ENCRYPTION_KEY` (e.g. `openssl rand -hex 32`) to enable AES-256 encryption with checksum verification on write. Keep the key separate from the backups.
- **Restore drill**: `bash deploy/restore.sh --check` restores the latest backup into a temporary database and verifies table counts and key rows, writing `restore_drill.json`.
- **Metrics & dashboards**: `/metrics` exposes queue, webhook, mail and backup metrics. Import [`deploy/grafana/dwz-shorturl-dashboard.json`](deploy/grafana/README.md) into Grafana and load `deploy/prometheus/alert-rules.yml` for alerting.

## 🔁 Migrating from YOURLS / Kutt / Shlink / Bitly

1. **Export** — YOURLS: dump the `yourls_url` table with `mysqldump` / phpMyAdmin (`.sql`) or export CSV and pick **YOURLS export**; Kutt: export links as JSON or CSV and pick **Kutt export**; Shlink: export the API JSON (`shortUrls.data`) or CSV and pick **Shlink export**; Bitly: export CSV and pick **Bitly export**; any other tool can use the generic `url,title,custom,expire_days` CSV / JSON.
2. **Preview** — open **Short links → Import**, pick the source, paste content or choose a local file (≤ 3 MB, max 500 rows) and click **Preview**. Nothing is written; every row reports `ok` / `duplicate` (reuses the existing link) / `error` with the reason.
3. **Short-code mapping** — the source keyword / slug / Back half becomes the custom code when it matches the DWZ rule (1–3 segments of 3–16 lowercase letters, digits, hyphens or underscores, first segment not a reserved path); an invalid code only makes that row fall back to an auto-generated code instead of failing the import. To keep old short URLs working, point the original short domain's DNS / reverse proxy at DWZ (old `/<code>` paths are served by DWZ), or run both systems side by side while you switch traffic.
4. **Import** — confirm the import to see the success / failure summary and download the failed-rows CSV (UTF-8 BOM) for row-level fixes and retries.
5. **Verify** — run **Link health checks** from **Short links** to confirm destinations are reachable.
6. **API import** — Shlink / Kutt / Bitly can also be pulled with **Remote API pull** in the import dialog (public addresses only, max 500 rows per run); YOURLS uses the SQL / CSV file import.

> Note: since v1.28 custom codes are 1–3 segments of 3–16 lowercase letters, digits, hyphens or underscores (e.g. `promo/2026`), and top-level names such as `admin`, `member`, `api`, `bio` and `assets` are reserved as the first segment. Links created by earlier versions keep working unchanged.

## 🧰 Admin console & API notes

- **Global search & notifications**: `Ctrl+K` searches pages and business data (links, members, domains, violation tickets) filtered by the current admin's permissions; the bell aggregates pending violations, expiring domains, failed webhooks, unverified members, expired/broken links and failed mail.
- **Account security**: login-device sessions (revoke one device or all others; revoked tokens stop working immediately), self-service TOTP, and an optional high-risk **step-up** policy (fresh TOTP required for config changes, deletions, key rotation, etc., valid for 10 minutes).
- **Link health checks**: every 2 hours a SSRF-hardened probe checks a batch of active destinations; 2 consecutive failures or 404/410 mark a link as broken — **observation only**, links are never auto-disabled.
- **Team workspaces**: links, domains, API keys, webhooks, audit logs and analytics are isolated by `X-Workspace-Id`; the top-bar switcher reloads the console with the selected workspace. Default workspace `id=1` holds all pre-upgrade data and cannot be deleted; new admins are added to the creator's workspace.
- **Webhook delivery queue**: subscribe to `link.created`, `link.clicked`, `link.updated`, `link.deleted`, `link.expired`, `link.health_broken` and `workspace.member_changed`. Events are persisted to `webhook_jobs` and delivered by background workers (4 workers, 45s lease, 30s/2m/10m backoff, max 4 attempts). Failed jobs can be retried from the console; the monitor page exposes queue depth and `/metrics` counters.
- **Trust & privacy settings**: **System settings → Data & logs** controls *Filter bot visits* (default on: crawlers, link previews, probes, headless browsers and scripted clients still follow redirects but are recorded with `is_bot=1` and excluded from stats, click counters, visit caps and `link.clicked`) and *Visitor IP storage* (`truncate` default, `full`, `hash`, `none`).
- **Public API & SDK**: canonical prefix `/public/api/v1/*` (`X-DWZ-API-Version: v1`); the legacy `/public/api/*` prefix still works with deprecation headers. Read-only analytics endpoints are available under `/public/api/v1/analytics/{overview,trend,top,countries,referrer-types,links/:id}` for API keys holding the `analytics.read` scope — always scoped to the key's workspace, with sanitised Top results; the public create response also includes the numeric `id`. Online reference: `api.html` (Chinese) / `api.en.html` (complete English reference); machine-readable contract: `openapi.json`; zero-dependency JS SDK: `sdk/dwz-shorturl.mjs` (+ `sdk/dwz-shorturl.d.ts`).

## 🧩 Links

📜 [Terms](terms.html) · 🛡️ [Privacy](privacy.html) · 🚨 [Report abuse](report.html) · 🧾 [Changelog](CHANGELOG.md) · 🛠️ [Contributing & operations guide](CONTRIBUTING.md) · [Security policy](SECURITY.md) · [Design baseline](DESIGN.md)
