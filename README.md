# Umami Go

**English** | [简体中文](./README.zh-CN.md) · [Repository](https://cnb.cool/nsuuu/go-umami) · [MIT License](./LICENSE)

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

### Bounded Domains (5 Domains, 19 Modules)

The backend enforces strict layered boundaries (`internal/<domain>/<seat>/{domain,application,infrastructure,interfaces}`) with four-layer isomorphism across source paths, HTTP routes (`/v1/<domain>/<seat>/{admin|me}`), permission codes, and frontend features (`apps/web/src/feature/<domain>/<seat>`). Cross-module communication flows exclusively through narrow domain interfaces wired in [cmd/fx/adapters.go](./cmd/fx/adapters.go).

| Domain | Modules | Responsibilities |
| --- | --- | --- |
| **`iam`** | `user`, `team`, `security`, `authn`, `apikey` | User lifecycle, 4-role Team RBAC, auth-surface rate limiting, TOTP 2FA & Step-Up, Argon2id/ES256/OIDC SSO authentication, Open API keys (`umk_*`) |
| **`workspace`** | `website`, `segment`, `link`, `board` | Websites, report timezones, data reset & public shares, Segments/Cohorts/Annotations, Short Links (`/q/:slug`) & Tracking Pixels (`/p/:slug`), Custom Boards |
| **`ingest`** | `event`, `vitals`, `telemetry` | Local ring WAL event pipeline, 1:1 `session_seq`, per-site rate limits, IP geolocation, Core Web Vitals grading, frontend error ingestion & RE2 stack deduplication |
| **`analytics`** | `rollup`, `overview`, `report`, `experience` | `xid8`-watermarked RoaringBitmap rollups, 3-tier exact-UV overview/realtime/sessions/events, Funnel/Retention/Attribution/Goals/Journey reports, Error & CWV analytics |
| **`platform`** | `settings`, `health`, `webembed` | Dynamic runtime settings (`config.Source` with 15s refresh) & data-retention GC worker, readiness/drain probe (`/v1/health/drain`), `embed.FS` SPA/script host & `/share/:slug` OG meta |

---

## Technology Stack

| Layer | Technologies |
| --- | --- |
| **Backend** | Go 1.27, Echo v5, Uber Fx, `pgx/v5`, `sqlc`, `RoaringBitmap/roaring/v2`, `golang.org/x/crypto` (Argon2id) |
| **Storage & Cache** | PostgreSQL 18 + TimescaleDB 2.x (required), PostgreSQL Read Replica (optional), Redis 7/8 via `go-redis/v9` (optional) |
| **Frontend** | Bun 1.4 (build/test tooling only), Vite 8, React 19, TypeScript 6, Tailwind CSS v4, `@heroui/react 3.2.9`, `@heroui-pro/react 1.1.0`, Recharts, MapLibre GL 6 |
| **Collector** | Zero-dependency TypeScript IIFE bundle (`packages/tracker`), gzip budget <= 2,252 bytes (`2.2 KB`) |

---

## Quick Start

### Option 1: Docker Compose (Recommended)

```bash
git clone https://cnb.cool/nsuuu/go-umami.git
cd go-umami
cp .env.example .env
# Edit .env to set POSTGRES_PASSWORD, INGEST_SALT, FIELD_ENCRYPTION_KEY, and BOOTSTRAP_ADMIN_PASSWORD
docker compose up -d --build
```

Services started by [docker-compose.yml](./docker-compose.yml):
- `timescaledb`: PostgreSQL 18 with TimescaleDB extension initialized automatically
- `redis`: Redis 7 LRU cache and distributed rate-limit store
- `umami`: Multi-stage production container (Debian bookworm-slim, zero Bun/Node runtime) listening on `http://localhost:8080`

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

---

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

---

## Configuration

All deployment-time configuration is loaded from environment variables (see [.env.example](./.env.example) and [shared/infrastructure/config/config.go](./shared/infrastructure/config/config.go)). Dynamic platform policies (registration switch, per-site rate limit, data retention days) are managed in the **Settings** console and refreshed every 15 seconds without restart.

| Variable | Default | Description |
| --- | --- | --- |
| `LISTEN_ADDR` | `:8080` | HTTP server listen address |
| `DATABASE_URL` | *(required)* | Primary PostgreSQL 18 / TimescaleDB connection string |
| `DATABASE_REPLICA_URL` | *(empty)* | Optional PostgreSQL read-replica DSN for analytics queries |
| `REDIS_URL` | *(empty)* | Optional Redis DSN (`redis://host:6379/0`); falls back to local memory if unset |
| `REDIS_KEY_PREFIX` | `umami` | Redis key namespace prefix |
| `INGEST_WAL_PATH` | `./data/lane1.wal` | Local ring WAL file path for Lane 1 event buffering |
| `INGEST_SALT` | *(dev default)* | High-entropy secret salt for privacy-preserving session hashing |
| `FIELD_ENCRYPTION_KEY` | *(dev default)* | Master encryption key for TOTP secrets and stored credentials |
| `CORS_ALLOWED_ORIGINS` | *(empty)* | Comma-separated allowed CORS origins (leave empty for same-origin hosting) |
| `IP_LOCATION_URL` | `https://v1.tqq.me/v1/ipLocation` | Optional IP geolocation lookup endpoint; set to `off` or `disabled` to disable |
| `IP_LOCATION_TIMEOUT_MS` | `1200` | IP geolocation HTTP timeout in milliseconds (`100`..`10000`) |
| `UMAMI_COMPAT_API_ENABLED` | `true` | Enable read-only `/api/websites/*` Umami ecosystem compatibility endpoints |
| `BOOTSTRAP_ADMIN_USERNAME` | `admin` | Initial administrator username (idempotent; does not overwrite existing accounts) |
| `BOOTSTRAP_ADMIN_PASSWORD` | *(none)* | Initial administrator password for first-time bootstrap |
| `BOOTSTRAP_DEMO_SEED` | `false` | Seed demo websites and sample events on an empty database |
| `TQQ_SSO_ENABLED` | `false` | Enable OpenID Connect / OAuth 2.0 SSO (PKCE `S256` + Back-Channel Logout 1.0) |
| `TQQ_SSO_DISPLAY_NAME` | `青桔通行证` | Display label shown on the login and account binding UI |
| `TQQ_SSO_ISSUER` | `https://accounts.tqq.me` | OIDC Issuer base URL |
| `TQQ_SSO_CLIENT_ID` | *(empty)* | OIDC Client ID |
| `TQQ_SSO_CLIENT_SECRET` | *(empty)* | Optional OIDC Client Secret (leave empty for public PKCE clients) |
| `TQQ_SSO_REDIRECT_URI` | *(empty)* | Fixed OIDC callback URL matching the IdP whitelist |
| `TQQ_SSO_SCOPES` | `openid profile email offline_access` | Space-delimited OIDC scopes |
| `TQQ_SSO_LOCAL_LOGIN_ENABLED` | `true` | Keep local username/password sign-in enabled alongside SSO |
| `TQQ_SSO_AUTO_PROVISION` | `true` | Automatically create local user records on first SSO login |
| `TQQ_SSO_ADMIN_EMAILS` | *(empty)* | Comma-separated verified emails granted administrator role |
| `TQQ_SSO_ADMIN_SUBJECTS` | *(empty)* | Comma-separated OIDC `sub` values granted administrator role |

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

This project ([nsuuu/go-umami](https://cnb.cool/nsuuu/go-umami)) is licensed under the [MIT License](./LICENSE).

- Product capabilities and API compatibility are modeled after [Umami](https://github.com/umami-software/umami) (MIT License).
- Third-party dependencies retain their respective licenses. Note that `@heroui-pro/react` in `apps/web` is a commercial component package governed by the HeroUI Pro license and requires a valid HeroUI Pro subscription to install.
