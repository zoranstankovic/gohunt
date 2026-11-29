# GoHunt

Personal job hunt tracking system built with Go, PostgreSQL, Echo v5, `templ`, HTMX, and Tailwind CSS. GoHunt gives every **User** an isolated workspace to discover **Job Postings** from external **Job Sources** (starting with Germany's Agentur für Arbeit API), organize target **Companies** and their **ATS** boards, triage incoming postings, and track **Applications** across **Application Stages** with an immutable **Status History**.

## Key Features

- **Per-User Workspace & Session Auth**: Email/password authentication with `argon2id` password hashing, HttpOnly session cookies, CSRF protection, and strict per-**User** data isolation.
- **Dashboard Overview (`/`)**: Live aggregate counts of **Applications** by **Application Stage**, count of `New` **Job Postings** waiting in the Inbox, upcoming follow-ups (`next_step_at`), and recent **Status History** entries.
- **Live Search & Job Posting Import (`/search`, `/postings`)**: Search Agentur für Arbeit via a rate-limited `JobSource` client, import **Job Postings** with preserved full description snapshots, deduplicate per-**User**, or enter manual postings.
- **Inbox & Triage (`/postings`)**: Filter and triage **Job Postings** across `New`, `Saved`, and `Dismissed` **Triage Status** tabs with HTMX live updates.
- **Saved Searches & Background Sync (`/saved-searches`)**: Define recurring search criteria synced automatically by an in-process background worker or triggered on demand.
- **Companies & ATS Directory (`/companies`)**: Manage target **Companies**, their **ATS**, careers board URLs, notes, and linked **Job Postings** / **Applications**.
- **Applications Pipeline & Status History (`/applications`)**: Track **Applications** linked to a **Job Posting** or created as unsolicited applications, transition freely across all seven **Application Stages** (`Wishlist`, `Applied`, `Interviewing`, `Offer`, `Rejected`, `Withdrawn`, `Ghosted`), and keep an immutable chronological **Status History**.

## Quickstart

### 1. Run with Docker Compose (Recommended)

From a fresh clone (requires Docker Desktop / Docker Engine with Compose v2):

```bash
docker compose up --build
```

Docker Compose starts PostgreSQL 17, runs embedded Goose migrations automatically on boot, builds the Tailwind CSS bundle and Go binary, and serves GoHunt at:

- App: [http://localhost:8080](http://localhost:8080)
- Health check: [http://localhost:8080/healthz](http://localhost:8080/healthz)

To stop and remove containers and database volume:

```bash
docker compose down -v
```

### 2. Local Development (without Docker for the Go app)

Requires Go 1.26+ and a running PostgreSQL instance (you can start just Postgres via `docker compose up -d postgres`).

```bash
# Install dev tools (templ, sqlc, goose, air)
make tools

# Run unit tests
make test

# Run integration & end-to-end tests (requires Docker for testcontainers-go)
make test-integration

# Run with live reload (Air + templ + Tailwind CSS; see .env.example for env vars)
make dev
```

### Common Make Targets

| Command | Description |
| --- | --- |
| `make test` | Run all unit tests (`go test -v ./...`) |
| `make test-integration` | Run PostgreSQL integration & end-to-end MVP tests via `testcontainers-go` |
| `make generate` | Regenerate `templ` components and `sqlc` database queries |
| `make css` | Compile minified Tailwind CSS bundle (`web/static/css/output.css`) |
| `make build` | Run codegen, build CSS, and compile `./bin/gohunt` |
| `make migrate-up` | Apply Goose SQL migrations against `DATABASE_URL` |

## Architecture Overview

GoHunt is a server-rendered Go monolith structured around domain packages with explicit interface seams, compile-time checked SQL (`sqlc`), and type-safe HTML templates (`templ`) enhanced with HTMX.

```mermaid
flowchart LR
    Browser["Browser (HTMX + Tailwind CSS)"]
    Echo["Echo v5 HTTP Server\n(internal/server + templ views)"]
    Services["Domain Services\nauth · company · jobposting\napplication · savedsearch · dashboard"]
    Worker["Background Sync Worker\n(internal/sync)"]
    JobSource["JobSource Seam\n(internal/jobsource/arbeitsagentur)"]
    DB[("PostgreSQL 17\nsqlc + embedded Goose migrations")]

    Browser <-->|"HTML / HTMX + CSRF + Session Cookie"| Echo
    Echo --> Services
    Echo -->|"Sync Now"| Worker
    Worker --> Services
    Services --> JobSource
    Services --> DB
    Worker --> DB
```

### Repository Layout

```text
cmd/gohunt/           Entrypoint: config, DB pool, embedded migrations, HTTP server & sync worker
internal/
  auth/               User registration, login, argon2id hashing, session storage
  company/            Per-User Company CRUD and Company matching/deduplication
  jobsource/          JobSource interface seam and Agentur für Arbeit API client
  jobposting/         External search/import, manual Job Postings, Inbox & Triage Status
  savedsearch/        Saved Searches CRUD and due-sync scheduling
  sync/               In-process background worker syncing enabled Saved Searches
  application/        Applications pipeline, free Application Stage transitions, Status History
  dashboard/          Read-model aggregate metrics for the authenticated Dashboard
  db/                 pgxpool setup, Goose migration runner, sqlc queries & generated code
  server/             Echo v5 router, auth/CSRF middleware, HTTP handlers, unit & E2E tests
  web/views/          templ HTML templates and view models
migrations/           Goose SQL schema migrations (embedded into the binary)
docs/adr/             Architecture Decision Records
GLOSSARY.md           Ubiquitous domain language
```

## Domain Model & Architecture Decisions

- Domain vocabulary: [GLOSSARY.md](GLOSSARY.md)
- Architecture Decision Records: [docs/adr/](docs/adr/)
  - [ADR 0001: Per-User Data Isolation](docs/adr/0001-per-user-data-isolation.md)
