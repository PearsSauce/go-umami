# Umami Go

**English** | [简体中文](./README.zh-CN.md) · [GitHub](https://github.com/PearsSauce/go-umami) · [CNB (China Mirror)](https://cnb.cool/nsuuu/go-umami) · [MIT License](./LICENSE)

Umami Go is a self-hosted web analytics platform engineered as a full-featured reimplementation of Umami v3.5.1 using **Go 1.27 + Echo v5 + PostgreSQL 18 / TimescaleDB** on the backend and **Bun + Vite 8 + React 19 + HeroUI v3** on the frontend. Both the management SPA and the zero-dependency tracking script (`script.js`, gzip <= 2.2 KB) are embedded into a single Go binary, requiring zero Bun or Node.js runtime in production.

---

## Key Features

- **Single-Binary Self-Hosting**: Compiles the backend API, background workers, embedded database migrations, React 19 SPA, and `script.js` collector into one self-contained `umami-server` executable.
- **100% Exact Unique Visitors Across All Timezones**: Uses PostgreSQL 18 + TimescaleDB with incremental RoaringBitmap rollups driven by `xid8` transaction watermarks to guarantee exact UV counts across arbitrary date ranges and IANA timezones without HyperLogLog approximation.
- **High-Throughput Non-Blocking Ingestion**: Public collection endpoints (`/api/send`, `/api/batch`) never open synchronous database transactions on the request path; events are buffered in a local ring WAL, rate-limited per website via token buckets, enriched with IP geolocation, and flushed asynchronously in batches.
- **Comprehensive Analytics & Visualizations**:
  - Website Overview with period-over-period comparisons, real-time active visitor stream, Sessions & Journey drawer, Event stream & Event Data property breakdowns.
  - Interactive tri-mode visitor map (**2D World**, **2D China Provincial Choropleth**, and **3D Globe with Flight Paths**) on both the Overview and Public Share pages.
  - Advanced Reports: Funnel, Exact Timezone Retention, Attribution, Conversion Goals, and User Journey flows.
  - Frontend Experience Monitoring: Error issue clustering with RE2 stack deduplication and Core Web Vitals (`LCP`, `INP`, `CLS`, `FCP`, `TTFB`) server-side rating & exact percentiles.
  - Workspace Assets: Custom multi-widget Boards, Segments & timeline Annotations, Short Links (`/q/:slug`) with QR code generation, 1x1 GIF Tracking Pixels (`/p/:slug`), Website Data Reset, and Public Share pages (`/share/:slug`) with dynamic OpenGraph metadata.
- **Enterprise IAM & Security Baseline**:
  - UUID v7 primary keys across entities, Argon2id password hashing (`m=64 MiB, t=3, p=4, keyLen=32`) with constant-work dummy verification on early-return paths.
  - ES256 JWT access tokens with `kid` rotation, atomic refresh-token CAS, Host-Only cookies, and live 3-tuple session verification (`IsActiveSessionFor`).
  - Multi-user administration, 4-role Team RBAC, Open API Keys (`Bearer umk_*`), RFC 6238 SHA-256 TOTP 2FA with recovery codes and Step-Up verification, plus OpenID Connect / OAuth 2.0 SSO with PKCE `S256`, Back-Channel Logout 1.0, and profile synchronization.
- **Optional Scaling Components**: Supports Redis 7/8 for distributed rate limiting and shared caching (automatically falling back to in-memory storage when `REDIS_URL` is unset) and optional PostgreSQL read-replica routing for analytics queries.
- **Zero-Downtime Data Migration CLI**: Includes `umami-migrate` to migrate historical data from original Umami v2/v3 via live PostgreSQL, live MySQL/MariaDB, or offline `.sql` / `.dump` / `.sql.gz` backups (including `pg_dump -Fc` `PGDMP` custom archives and `mysqldump`) with checkpoint resume, automatic rollup rebuild, and per-website reconciliation.

---

## Architecture

```mermaid
flowchart LR
    Browser["Tracked Site (script.js <= 2.2 KB)"] -->|"POST /api/send, /api/batch, /api/vitals, /api/error"| Ingest["Ingest Domain (Ring WAL + Token Bucket + IP Geo)"]
    Admin["Console SPA / Share Page (Embedded React 19 + HeroUI v3)"] -->|"REST /v1/* & /api/share/*"| API["Echo v5 HTTP Surface + IAM AuthN/RBAC"]
    API --> Workspace["Workspace Domain (Websites, Segments, Links, Boards)"]
    API --> Analytics["Analytics Domain (Overview, Reports, Experience)"]
    Ingest -->|"Async Batch RunTx"| PG[("PostgreSQL 18 / TimescaleDB")]
    PG -->|"xid8 Incremental Watermark"| Rollup["Analytics Rollup Worker (RoaringBitmap Exact UV)"]
    Rollup --> PG
    Workspace --> PG
    Analytics -->|"Primary or Read Replica"| PG
    API -. "Optional" .-> Redis[("Redis 7/8 (Rate Limit & Shared Cache)")]
```

### Bounded Domains (5 Domains, 20 Modules)

The backend enforces strict layered boundaries (`internal/<domain>/<seat>/{domain,application,infrastructure,interfaces}`) with four-layer isomorphism across source paths, HTTP routes (`/v1/<domain>/<seat>/{admin|me}`), permission codes, and frontend features (`apps/web/src/feature/<domain>/<seat>`). Cross-module communication flows exclusively through narrow domain interfaces wired in [cmd/fx/adapters.go](./cmd/fx/adapters.go). (`ingest/recording` for Replay/Heatmap is deferred for a future release.)

| Domain | Modules | Responsibilities |
| --- | --- | --- |
| **`iam`** | `user`, `team`, `security`, `authn`, `apikey` | User lifecycle, 4-role Team RBAC, auth-surface rate limiting, TOTP 2FA & Step-Up, Argon2id/ES256/OIDC SSO authentication, Open API keys (`umk_*`) |
| **`workspace`** | `website`, `segment`, `link`, `board` | Websites, report timezones, data reset & public shares, Segments/Cohorts/Annotations, Short Links (`/q/:slug`) & Tracking Pixels (`/p/:slug`), Custom Boards |
| **`ingest`** | `event`, `vitals`, `telemetry` | Local ring WAL event pipeline, 1:1 `session_seq`, per-site rate limits, IP geolocation, Core Web Vitals grading, frontend error ingestion & RE2 stack deduplication |
| **`analytics`** | `rollup`, `overview`, `report`, `experience` | `xid8`-watermarked RoaringBitmap rollups, 3-tier exact-UV overview/realtime/sessions/events, Funnel/Retention/Attribution/Goals/Journey reports, Error & CWV analytics |
| **`platform`** | `settings`, `health`, `mcp`, `webembed` | Dynamic runtime settings (`config.Source` with 15s refresh) & data-retention GC worker, readiness/drain probe (`/v1/health/drain`), read-only MCP Streamable HTTP server (`/mcp`), `embed.FS` SPA/script host & `/share/:slug` OG meta |

---

## Technology Stack

| Layer | Technologies |
| --- | --- |
| **Backend** | Go 1.27, Echo v5, Uber Fx, `pgx/v5`, `sqlc`, `RoaringBitmap/roaring/v2`, `golang.org/x/crypto` (Argon2id) |
| **Storage & Cache** | PostgreSQL 18, TimescaleDB 2.x for hypertables and compression, optional PostgreSQL read replica and Redis 7/8 via `go-redis/v9` |
| **Frontend** | Bun 1.4 (build/test tooling only), Vite 8, React 19, TypeScript 6, Tailwind CSS v4, `@heroui/react 3.2.9`, `@heroui-pro/react 1.1.0`, Recharts, MapLibre GL 6 |
| **Collector** | Zero-dependency TypeScript IIFE bundle (`packages/tracker`), gzip budget <= 2,252 bytes (`2.2 KB`) |

---

## Quick Start

### Option 1: Docker Compose (Recommended)

```bash
# GitHub
git clone https://github.com/PearsSauce/go-umami.git
# China Mirror (CNB)
# git clone https://cnb.cool/nsuuu/go-umami.git

cd go-umami
cp .env.example .env
# Edit .env to replace the 5 required secrets and credentials
docker compose up -d
# Or build locally from source: docker compose up -d --build
```

Services started by [docker-compose.yml](./docker-compose.yml):
- `timescaledb`: PostgreSQL 18 with TimescaleDB extension initialized automatically
- `redis`: Redis 7 LRU cache and distributed rate-limit store
- `umami`: Production image (Debian bookworm-slim, zero Bun/Node runtime) listening on `http://localhost:8080`:
  - GitHub Container Registry (`linux/amd64`, `linux/arm64`): `ghcr.io/pearssauce/go-umami:latest`
  - CNB China Mirror Registry (recommended in Mainland China): `docker.cnb.cool/nsuuu/go-umami:latest`

If you already run PostgreSQL 18 externally, you can start the container directly with only the 5 required variables (replace the image with `docker.cnb.cool/nsuuu/go-umami:latest` for Mainland China acceleration):

```bash
docker run -d --name go-umami -p 8080:8080 -v umami_data:/data \
  -e DATABASE_URL="postgres://umami:password@pg-host:5432/umami?sslmode=disable" \
  -e INGEST_SALT="replace-with-32byte-random-ingest-salt" \
  -e FIELD_ENCRYPTION_KEY="replace-with-32byte-random-master-key" \
  -e BOOTSTRAP_ADMIN_USERNAME="admin" \
  -e BOOTSTRAP_ADMIN_PASSWORD="ChangeMeStrongPass2026" \
  ghcr.io/pearssauce/go-umami:latest
```

Verify health:

```bash
curl -fsS http://localhost:8080/v1/health/drain
```

### Option 2: Build and Run Single Binary Locally

Prerequisites: Go 1.27+, Bun 1.4+, and a reachable PostgreSQL 18 instance.

```bash
# Install frontend dependencies and build the embedded single binary
bun install --frozen-lockfile
make build-single-binary

# Start umami-server (embedded schema migrations run automatically on startup)
LISTEN_ADDR=":8080" \
DATABASE_URL="postgres://umami:password@localhost:5432/umami?sslmode=disable" \
INGEST_SALT="replace-with-random-ingest-salt" \
FIELD_ENCRYPTION_KEY="replace-with-32byte-random-key" \
BOOTSTRAP_ADMIN_USERNAME="admin" \
BOOTSTRAP_ADMIN_PASSWORD="ChangeMeStrongPass2026" \
./bin/umami-server
```

Open `http://localhost:8080/` and sign in with the bootstrapped administrator credentials.

### Database upgrades and existing hypertables

Point `DATABASE_URL` directly at the PostgreSQL 18 primary as the table owner. Start with the new binary's read-only check. Verify the database, schema, versions, pending migrations and per-table actions in the JSON output. For Compose, replace the binary path with `docker compose run --rm --no-deps umami`.

```bash
./bin/umami-server db check
```

Exit code 0 means ready, 1 means action required or check failed, and 2 indicates invalid arguments or connection configuration. Plain PostgreSQL works independently. Add `--require-timescale` for strict validation. If `timescale_preloaded` is `null`, ask the database administrator to verify the hidden preload setting. When history is missing, a module has gaps, a checksum differs or an applied version is unknown, reconcile the backup and application version before continuing. Keep the migration history intact.

**Verify a restore from backup, budget disk and WAL space, and stop all writers before applying changes.** Run only the applicable steps in a maintenance window. These commands leave PostgreSQL and extension installation to the administrator.

1. For pending schema migrations, run `./bin/umami-server db migrate --apply --timeout 30m`. Each migration commits separately. Migrate large tables before starting the service, which has a 60-second startup migration deadline.
2. To enable TimescaleDB, have the administrator preload the library, restart as needed and run `CREATE EXTENSION IF NOT EXISTS timescaledb;` in the target database. If the extension was installed later, the original conditional migrations are already recorded. Restarting skips them. Run `./bin/umami-server db check --require-timescale` to identify ordinary tables and their sizes.
3. Run `./bin/umami-server db timescale --apply --timeout 30m`. Add `--table ingest_website_events` to convert one table first. Each table is locked, converted, checked and committed separately. The command waits up to 15 seconds for another migration and up to 2 seconds per table lock. After a timeout, investigate contention, check again and retry. Committed tables remain converted. A full rollback requires restoring a backup. Review incompatible indexes, partitions or policies manually.
4. Rerun `./bin/umami-server db check --require-timescale` to verify six hypertables and three seven-day compression policies before resuming writes. For plain PostgreSQL, use `db check` alone.

For integration tests, set `TEST_TIMESCALE_DATABASE_URL` to a dedicated PostgreSQL 18 instance with TimescaleDB installed and run `make test-timescale`. The test account needs permission to create databases, schemas and extensions. The tests remove their own objects. Keep this instance separate from production.

---

Startup, explicit migrations and offline imports share a target database preflight. The `status` field is `ready`, `degraded` or `blocked`. Plain PostgreSQL and pending hypertable conversions allow degraded operation. Read-only targets, inconsistent migration history, incompatible structures and automatic retention that bypasses application watermarks block writes. Startup applies safe pending migrations. Imports with `--apply-schema=false` require the target to be current. Migration 007 starts measuring existing backfill wait times at upgrade.

### Runtime monitoring and report coverage

Admins can open Settings → Runtime status to view the four queues, pool usage, replica lag, rollups, backfills, cleanup and compression failures. Samples update every 15 seconds. Queue counters start when the process starts. Alert changes are logged. The public drain probe stays separate.

`GET /v1/platform/health/admin/runtime` requires an interactive admin session. To scrape each instance with Prometheus, set a dedicated `METRICS_BEARER_TOKEN`, use HTTPS and load the [alert rules](deploy/prometheus/umami.rules.yml) through `rule_files`. Route notifications by `severity` in Alertmanager.

```yaml
scrape_configs:
  - job_name: umami
    scheme: https
    metrics_path: /v1/platform/health/admin/metrics
    authorization:
      type: Bearer
      credentials_file: /run/secrets/umami_metrics
    static_configs:
      - targets: ["analytics.example.com"]
```

Retention, funnels, attribution, goals and journeys return `coverage`. A `history_gap` suppresses incomplete results and CSV export. When only `lookback_coverage` has a gap, attribution keeps verified conversions and exposes `source_status` to distinguish unknown, direct and known channels in CSV and MCP results.

### Release checks

Use Bun 1.4.5 with `bun install --frozen-lockfile` and `make webembed-check` to rebuild and compare all assets. On drift, run `make build-single-binary` and include the regenerated embedded files. GitHub and CNB require the HeroUI Pro CI credential `HEROUI_AUTH_TOKEN` during trusted dependency installation. External contributions without credentials require a trusted rebuild. PostgreSQL 18, TimescaleDB and container health checks precede publication. Runtime images remain independent of Bun and Node.

## Tracking Script & API Integration

### Embedding `script.js`

Add the tracking tag inside `<head>` on each tracked website (obtain the Website ID from **Websites -> Settings**):

```html
<script
  defer
  src="https://analytics.example.com/script.js"
  data-website-id="01950000-0000-7000-8000-000000000001"
></script>
```

Supported script attributes and client APIs:
- Attributes: `data-host-url`, `data-auto-track="false"`, `data-domains="a.com,b.com"`, `data-do-not-track="true"`, `data-exclude-search="true"`, `data-exclude-hash="true"`, `data-tag="prod"`, `data-before-send="myHook"`.
- Declarative click tracking: `data-umami-event="signup"` and `data-umami-event-<key>="<value>"`.
- Programmatic API: `window.umami.track(eventName, props)`, `window.umami.track((props) => ({ ...props, url }))`, and `window.umami.identify(distinctId, traits)`.

### HTTP Endpoints & Compatibility Layer

- **Native Console API**: `/v1/<domain>/<seat>/{admin|me}/*` (authenticated via Host-Only cookies, ES256 Bearer token, or `Bearer umk_*` API key).
- **Public Collection & Share Surfaces**: `POST /api/send`, `POST /api/batch`, `POST /api/vitals`, `POST /api/error`, `GET /share/:slug`, `GET /api/share/:slug/overview`, `GET /q/:slug`, `GET /p/:slug`.
- **Optional Umami Read-Only Compatibility API** (enabled when `UMAMI_COMPAT_API_ENABLED=true`, allowing existing Umami ecosystem tools to connect without changes):
  - `GET /api/me`
  - `GET /api/websites`
  - `GET /api/websites/:website_id/active`
  - `GET /api/websites/:website_id/stats`
  - `GET /api/websites/:website_id/pageviews`
  - `GET /api/websites/:website_id/metrics`
  - `GET /api/websites/:website_id/event-data/events`

### AI Agent Operations Analysis (MCP Server)

Umami Go embeds a stateless **Streamable HTTP MCP** endpoint (`POST /mcp`, enabled by default via `MCP_ENABLED=true`) powered by the official Go MCP SDK. It reuses existing read-only `Bearer umk_*` API keys (no database migrations, strict tenant isolation, per-key rate limiting, and external-text prompt-injection sanitization).

Configure any remote-MCP compatible client (Claude, Cursor, Kettu, Dify, Cherry Studio, etc.) with a single entry:

```json
{
  "mcpServers": {
    "go-umami": {
      "url": "https://analytics.example.com/mcp",
      "headers": {
        "Authorization": "Bearer umk_your_read_only_api_key"
      }
    }
  }
}
```

Included read-only operational capabilities (granting `analytics:read` unlocks all 10 read-only operational tools including the minimal site directory; keys can optionally be restricted to specific `website_ids`, and platform administrators may explicitly grant `admin:analytics:read` for cross-tenant read-only analytics inspection):
- **10 Operational Tools**: `list_websites`, `compare_websites_summary` (multi-site ranking with MoM/WoW growth), `get_operations_brief` (one-call KPIs + deltas + anomaly days + top breakdowns + annotations + experience snapshot), `get_dimension_breakdown`, `get_realtime_traffic`, `get_lifetime_totals`, `get_campaign_links` (short links & pixels), `get_event_data`, `analyze_conversion` (`goals` / `funnel` / `attribution` / `retention` / `journey`), and `get_experience_health` (errors & Core Web Vitals).
- **3 Operational Prompts**: `ops_weekly_report`, `ops_anomaly_diagnosis`, and `ops_campaign_review`.

---

## Configuration

Deployment-time configuration is loaded from environment variables (parsing logic in [shared/infrastructure/config/config.go](./shared/infrastructure/config/config.go)). Dynamic platform policies (registration switch, per-site rate limit, data retention days, site title/logo/footer) are managed in the **Settings** console and refreshed every 15 seconds without restart.

### Required Environment Variables

Minimal template: [.env.example](./.env.example). Only these variables are needed for production startup (when using [docker-compose.yml](./docker-compose.yml), `DATABASE_URL` is assembled automatically from `POSTGRES_PASSWORD`):

| Variable | Required When | Description |
| --- | --- | --- |
| `DATABASE_URL` | Always (direct run / binary) | Primary PostgreSQL 18 / TimescaleDB connection string (auto-composed from `POSTGRES_PASSWORD` in Docker Compose) |
| `INGEST_SALT` | Always in `prod` | High-entropy secret salt for privacy-preserving session hashing (default/placeholder values are rejected in `prod`) |
| `FIELD_ENCRYPTION_KEY` | Always in `prod` | Master encryption key for TOTP secrets and external SSO credentials (>= 16 chars; placeholders are rejected in `prod`) |
| `BOOTSTRAP_ADMIN_USERNAME` | First-time empty DB | Initial administrator username (idempotent; does not overwrite existing accounts) |
| `BOOTSTRAP_ADMIN_PASSWORD` | First-time empty DB | Initial administrator password (safe to remove after the admin account is created) |

### Optional Environment Variables

Full copy-ready reference: [.env.optional.example](./.env.optional.example). All optional variables have safe defaults or stay disabled until configured; with Docker Compose, simply copy any needed line into `.env`.

<details>
<summary>Expand all optional environment variables by category</summary>

#### 1. Runtime & Ports

| Variable | Default | Description |
| --- | --- | --- |
| `APP_ENV` | `prod` | Runtime mode: `prod` (enforces secret validation, disables demo seed) or `dev` |
| `LISTEN_ADDR` | `:8080` | HTTP listen address for direct binary execution (`:8080` inside container) |
| `INGEST_WAL_PATH` | `./data/lane1.wal` | Main event WAL path (`/data/lane1.wal` in the container). Use a separate persistent volume or path per instance. Keep the adjacent `.lock` file in place while running. |
| `INGEST_WAL_SYNC_ON_APPEND` | `false` | Sync each main event batch to disk before acknowledging it. This reduces exposure to power loss at the cost of request latency. The default uses buffered writes. |
| `SPOOL_DIR` | Empty | Vitals, telemetry and link hits default to memory. Set a private, persistent directory per instance (e.g. `/data/spool`) to journal unacknowledged records in separate local files. Synchronous disk commits add latency. Allow for peak disk usage. |
| `VITALS_SPOOL_CAPACITY`, `TELEMETRY_SPOOL_CAPACITY`, `LINK_HITS_SPOOL_CAPACITY` | `4096` each | Per-queue limits of 1–65536 records. Shrinking preserves existing backlog. Full link queues count drops while redirects continue. |
| `METRICS_BEARER_TOKEN` | Empty | Dedicated random Prometheus token. Scraping is disabled below 32 bytes. |
| `UMAMI_COMPAT_API_ENABLED` | `true` | Enable read-only `/api/websites/*` Umami ecosystem compatibility endpoints |
| `MCP_ENABLED` | `true` | Enable read-only stateless Streamable HTTP MCP endpoint (`POST /mcp`) for AI Agents |
| `MCP_RATE_LIMIT_PER_MIN` | `60` | Per-API-Key rate limit on `/mcp` (`10`..`600` requests/min) |
| `UMAMI_PORT` | `8080` | Host port mapping used by Docker Compose |

#### 2. Database Tuning & Read Replica

| Variable | Default | Description |
| --- | --- | --- |
| `DATABASE_REPLICA_URL` | *(empty)* | Optional PostgreSQL read-replica DSN for analytics queries |
| `POSTGRES_USER` / `POSTGRES_DB` / `POSTGRES_PORT` | `umami` / `umami` / `5432` | PostgreSQL container parameters used by Docker Compose |
| `PG_SHARED_BUFFERS` / `PG_EFFECTIVE_CACHE_SIZE` | `1GB` / `3GB` | PostgreSQL memory tuning parameters used by Docker Compose |

#### 3. Redis Shared Cache & Distributed Rate Limiting

| Variable | Default | Description |
| --- | --- | --- |
| `REDIS_URL` | *(empty)* | Optional Redis/DragonflyDB DSN (`redis://host:6379/0`); falls back to local memory if unset |
| `REDIS_KEY_PREFIX` | `umami` | Redis key namespace prefix |
| `REDIS_PORT` / `REDIS_MAXMEMORY` | `6379` / `256mb` | Redis container parameters used by Docker Compose |

#### 4. Reverse Proxy, CDN Real IP & CORS

| Variable | Default | Description |
| --- | --- | --- |
| `TRUSTED_PROXY_CIDRS` | Loopback + RFC1918 / Docker subnets | Trusted reverse proxy CIDRs; set to `none` when exposed directly to the public internet without a proxy |
| `TRUSTED_CLIENT_IP_HEADER` | *(empty)* | Trusted CDN/WAF real-IP header name (e.g., `True-Client-IP` for Alibaba Cloud ESA, `CF-Connecting-IP` for Cloudflare) |
| `CORS_ALLOWED_ORIGINS` | *(empty)* | Comma-separated allowed CORS origins for `/v1/*` console APIs (public `/api/send` already allows cross-origin collection) |

#### 5. IP Geolocation

| Variable | Default | Description |
| --- | --- | --- |
| `IP_LOCATION_URL` | `https://v1.tqq.me/v1/ipLocation` | Optional IP geolocation endpoint; set to `off` or `disabled` for fully offline operation |
| `IP_LOCATION_TIMEOUT_MS` | `1200` | IP geolocation HTTP timeout in milliseconds (`100`..`10000`) |

#### 6. OIDC / OAuth 2.0 Single Sign-On (Disabled by Default)

| Variable | Default | Description |
| --- | --- | --- |
| `BOOTSTRAP_ADMIN_EMAIL` | *(empty)* | Optional verified email bound to the bootstrapped admin for seamless first-time SSO claim |
| `TQQ_SSO_ENABLED` | `false` | Enable OpenID Connect / OAuth 2.0 SSO (PKCE `S256` + Back-Channel Logout 1.0) |
| `TQQ_SSO_DISPLAY_NAME` | `青桔通行证` | Display label shown on the login and account binding UI |
| `TQQ_SSO_ISSUER` | `https://accounts.tqq.me` | OIDC Issuer base URL (compatible with any standard OIDC provider) |
| `TQQ_SSO_CLIENT_ID` | *(empty)* | OIDC Client ID |
| `TQQ_SSO_CLIENT_SECRET` | *(empty)* | Optional OIDC Client Secret (leave empty for public PKCE clients) |
| `TQQ_SSO_REDIRECT_URI` | *(empty)* | Fixed OIDC callback URL matching the IdP whitelist |
| `TQQ_SSO_SCOPES` | `openid profile email offline_access` | Space-delimited OIDC scopes |
| `TQQ_SSO_LOCAL_LOGIN_ENABLED` | `true` | Keep local username/password sign-in enabled alongside SSO |
| `TQQ_SSO_AUTO_PROVISION` | `true` | Automatically create local user records on first SSO login |
| `TQQ_SSO_ADMIN_EMAILS` | *(empty)* | Comma-separated verified emails granted administrator role |
| `TQQ_SSO_ADMIN_SUBJECTS` | *(empty)* | Comma-separated OIDC `sub` values granted administrator role |

#### 7. Local Development & Migration CLI Only

| Variable | Default | Description |
| --- | --- | --- |
| `BOOTSTRAP_DEMO_SEED` | `false` | Seed demo websites and sample events (only effective when `APP_ENV=dev`; ignored in `prod`) |
| `SOURCE_DATABASE_URL` / `SOURCE_SQL_FILE` / `TARGET_DATABASE_URL` | *(empty)* | Used exclusively by the `umami-migrate` CLI (ignored by `umami-server`) |

</details>

---

## Migrating from Original Umami v2 / v3

The repository ships a standalone migration CLI (`cmd/migrate-umami`) supporting original Umami v2.0 through v3.5+ schemas with dynamic table/column probing (including `session.subdivision1` vs `session.region`, `website.share_id` vs v3.5+ `public.share`, `event_data` JSONB folding, and v3 assets `team`, `link`, `pixel`, `segment`, `board`).

### Supported Migration Sources

1. **Live Database (`--source-dsn`)**: PostgreSQL and MySQL / MariaDB (`mysql://` Prisma URLs or Go MySQL DSNs).
2. **Offline Backup File (`--source-sql`)**:
   - `pg_dump` plain-text SQL (`COPY` / `INSERT`) in `.sql` or `.sql.gz`
   - `pg_dump -Fc` custom binary archive (`PGDMP`), raw `.dump` or `.sql.gz`-wrapped (streamed transparently via `pg_restore`)
   - `mysqldump` multi-row `INSERT` dumps in `.sql` or `.sql.gz`

### Running with the Local Binary

```bash
make build-migrate-cli

# 1. Read-only preflight dry run (no target writes)
./bin/umami-migrate \
  --source-sql "/path/to/umami_backup.sql.gz" \
  --target-dsn "postgres://umami:password@localhost:5432/umami?sslmode=disable" \
  --dry-run

# 2. Full migration with checkpoint resume, rollup rebuild, and per-website reconciliation
./bin/umami-migrate \
  --source-sql "/path/to/umami_backup.sql.gz" \
  --target-dsn "postgres://umami:password@localhost:5432/umami?sslmode=disable" \
  --default-tz "Asia/Shanghai" \
  --merge-users=true \
  --batch-size 5000 \
  --checkpoint-file "./data/migrate.checkpoint.json" \
  --verify=true
```

To migrate directly from a live PostgreSQL or MySQL source, replace `--source-sql` with `--source-dsn`:

```bash
./bin/umami-migrate \
  --source-dsn "mysql://umami:password@legacy-host:3306/umami" \
  --target-dsn "postgres://umami:password@localhost:5432/umami?sslmode=disable" \
  --default-tz "Asia/Shanghai" \
  --verify=true
```

### Running with Docker Compose Profile

```bash
docker compose --profile migrate run --rm migrate \
  --source-dsn "postgres://umami:password@legacy-host:5432/umami?sslmode=disable" \
  --target-dsn "postgres://umami:umami_change_me@timescaledb:5432/umami?sslmode=disable" \
  --default-tz "Asia/Shanghai" \
  --verify=true
```

> **Password & Account Merge Policy**: Original Umami stores `bcrypt` password hashes, whereas Umami Go enforces `Argon2id`. Newly imported users receive a temporary Argon2id hash derived from `--temp-password` (or an unguessable random placeholder if omitted) and should reset passwords after cutover. When `--merge-users=true` (default), usernames that already exist in the target database (such as `admin`) reuse the existing target user ID while preserving their current password and SSO bindings.

---

## Repository Layout

```text
.
├── api/                    # OpenAPI specifications
├── apps/web/               # React 19 + Vite 8 + HeroUI v3 management SPA & E2E smoke tests
├── bench/                  # PostgreSQL 18 exact-UV & workload verification PoC
├── cmd/
│   ├── server/             # Single-binary server entrypoint (umami-server)
│   ├── migrate-umami/      # Umami v2/v3 online & offline SQL/PGDMP migration CLI (umami-migrate)
│   └── fx/                 # Module assembly, HTTP lifecycle & cross-seat narrow adapters
├── deploy/postgres/        # TimescaleDB initialization SQL
├── internal/               # 5 domains (iam, workspace, ingest, analytics, platform), 19 modules
├── packages/tracker/       # Zero-dependency script.js collector (<= 2.2 KB gzip)
├── shared/                 # Shared config, database tx helpers, cache, auth & error types
└── tests/golden/           # PostgreSQL 18 integration & exact-UV golden tests
```

---

## License

This project ([GitHub: PearsSauce/go-umami](https://github.com/PearsSauce/go-umami) · [CNB China Mirror: nsuuu/go-umami](https://cnb.cool/nsuuu/go-umami)) is licensed under the [MIT License](./LICENSE).

- Product capabilities and API compatibility are modeled after [Umami](https://github.com/umami-software/umami) (MIT License).
- Third-party dependencies retain their respective licenses. Note that `@heroui-pro/react` in `apps/web` is a commercial component package governed by the HeroUI Pro license and requires a valid HeroUI Pro subscription to install.
