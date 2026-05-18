# PROJECT — html2rss in Go (MVP)

Status: **APPROVED**
Created: 2026-05-18
Approved: 2026-05-18 (user edits: container port → 8180)
Working directory: `D:\Github\HTML2RSS`
Upstream reference (Ruby): `https://github.com/html2rss/html2rss` (to be cloned at `D:\Github\html2rss_ruby_ref`)
Target repo (currently Ruby, eventually Go): `https://github.com/TeeJS/html2rss_go`

---

## 1. The one thing this must do

Serve valid RSS 2.0 feeds over HTTP — one URL per configured site — from a single Docker container, with a **web UI for adding feeds by pasting a URL** (auto-discovery first, manual CSS-selector form as fallback).

Concretely: my daily briefing fetches `http://host:port/feed/<slug>.xml` and gets RSS 2.0 it can ingest.

## 2. What would be wrong if we shipped "working" software without each non-negotiable

- **N1 — Briefing-compatible RSS over HTTP.** If `GET /feed/<slug>.xml` doesn't return RSS 2.0 the briefing accepts, nothing else matters.
- **N2 — Adding feeds via the UI is the supported path.** If adding a feed requires editing YAML on disk, the "web UI" premise is abandoned. Editing YAML directly stays *possible* (it's the storage format), but the UI MUST be a complete, unaided path from "I have a URL" → "feed is served."
- **N3 — State survives container restarts.** YAML feed configs live in a mounted volume; loss of feeds on `docker restart` is a fail.
- **N4 — Auto-discovery actually works on common cases.** If it falls through to manual selectors on *every* site, "auto-discover first" is a fiction. Must succeed unaided on sites with `<link rel="alternate" type="application/rss+xml">` and on at least one common article-listing pattern.
- **N5 — Manual selector fallback actually works.** When auto-discovery fails, the UI form must produce a working feed without hand-editing YAML afterward.

## 3. Off-limits workarounds (anti-goals)

- ❌ "Just edit the YAML by hand to add a feed" as the supported add-feed path. (Punts on N2.)
- ❌ Storing feed configs in memory only / no volume. (Punts on N3.)
- ❌ Producing RSS that doesn't validate against the RSS 2.0 spec. Output must round-trip through a public RSS validator on at least one happy-path feed before we call it done.
- ❌ Skipping the manual-selector form because auto-discovery "covers most cases." (Punts on N5.)
- ❌ Internet exposure / auth deferral creep: the deployment story stays **local network only, no auth**, and we document that. If that constraint changes, the charter changes first.
- ❌ Pulling in a JS framework / SPA. UI is server-rendered HTML (`html/template`) + a sprinkle of HTMX or vanilla JS. Keeps the container small and avoids a Node build step.

## 4. Deployment target + backup location

- **Deploy:** Docker image (multi-stage build → small final image, likely `scratch` or `alpine`). Container exposes one TCP port (proposed: **8180**). Mounted volume holds YAML feed configs.
- **Volume layout (proposed):**
  - `/data/feeds/<slug>.yml` — one YAML file per feed (per your choice)
  - `/data/cache/` — optional disk cache (TTL cache may stay in-memory only for MVP)
- **Backups (Directive #2):** `D:\Github\HTML2RSS\.backups\<YYYY-MM-DD_HHMMSS>\` for any destructive change to files already in the repo. `.backups/` added to `.gitignore`.

## 5. Verification — how we know it's done

Each item is a concrete, runnable check.

- **V1 (N1, N4):** With container running, in the UI paste a URL of a site that publishes `<link rel="alternate" type="application/rss+xml">` (e.g., a well-known blog). UI auto-discovers, creates a feed. `curl http://localhost:8180/feed/<slug>.xml` returns RSS 2.0 that passes `https://validator.w3.org/feed/` (or equivalent).
- **V2 (N5):** Paste a URL of a site **without** discovery hints. UI shows the manual-selector form. Filling in item / title / link / date selectors produces a working feed served at `/feed/<slug>.xml`, valid RSS.
- **V3 (N3):** `docker restart <container>` (or `docker compose down && up`) — both feeds from V1 and V2 are still listed in the UI and still serve.
- **V4 (cache):** Fetch a feed twice within TTL. Second response is served from cache (verified via header `X-Cache: HIT` or equivalent + log). After TTL, refetch triggers a re-scrape.
- **V5 (briefing end-to-end):** Daily briefing successfully ingests at least one feed produced by this service.

## Proposed tech stack (for your sign-off)

- **Language/runtime:** Go 1.23+ (most recent stable; honest cutoff for stdlib `http.ServeMux` patterns).
- **HTTP server:** stdlib `net/http` + `http.ServeMux` (Go 1.22+ pattern matching). No router dependency.
- **HTML parsing:** `github.com/PuerkitoBio/goquery` (jQuery-like selectors over `golang.org/x/net/html`).
- **RSS generation:** `github.com/gorilla/feeds` (handles RSS 2.0 serialization correctly; well-tested).
- **YAML:** `gopkg.in/yaml.v3`.
- **UI:** `html/template` + HTMX (single small `<script>` include — no build step).
- **Cache:** in-memory `map[slug]cachedFeed` with per-entry TTL; mutex-guarded. Persistence not required for MVP.
- **Auto-discovery, in order:**
  1. `<link rel="alternate" type="application/rss+xml">` → if it exists, the site already has a feed; surface that and ask whether to proxy/passthrough or scrape.
  2. JSON-LD `schema.org/Article` blocks and OpenGraph metadata on the page itself (single-article auto-recognition).
  3. Heuristic article-list selectors: `<article>`, `[class*="post"]`, `[class*="entry"]`, common list patterns.
  4. Fall through to manual form.
- **Per-host HTTP behavior:** sane timeouts (10s connect / 30s total), User-Agent identifying the service, simple per-host rate limit (1 req/sec default) to be a good citizen.

## Proposed repo layout

```
D:\Github\HTML2RSS\
├── PROJECT.md                  # this file
├── README.md
├── go.mod / go.sum
├── Dockerfile                  # multi-stage
├── docker-compose.yml          # for local dev/run
├── .gitignore                  # includes .backups/, /data/
├── .backups/                   # timestamped backups (gitignored)
├── cmd/
│   └── html2rss/main.go        # entrypoint: wire config, start server
├── internal/
│   ├── config/                 # YAML schema, load/save per-feed files
│   ├── discover/               # auto-discovery pipeline
│   ├── scrape/                 # fetch + extract using goquery
│   ├── rss/                    # build RSS 2.0 output (gorilla/feeds)
│   ├── cache/                  # TTL cache
│   ├── server/                 # http handlers (UI + /feed/*.xml + API)
│   └── ui/                     # html/template files + static assets
└── testdata/                   # fixture HTML pages for parser tests
```

## Open questions (non-blocking — flag and decide later)

- **OQ1 — git strategy for `TeeJS/html2rss_go` repo.** It currently holds Ruby. Options when we're ready to publish: (a) push to a new `go-rewrite` branch, eventually swap `main`; (b) archive current contents to a `ruby-legacy` branch then replace `main`; (c) brand new repo. Not blocking MVP work locally.
- **OQ2 — RSS feed for a site that *already* publishes RSS** (N4 step 1): proxy/passthrough vs. scrape-and-rebuild. Default: surface the existing feed URL in the UI and let the briefing point at the upstream directly. Confirm before implementing.
- **OQ3 — Logging.** Plain stdlib `log/slog` JSON output to stdout (container-friendly) — calling this out so it doesn't bloat into a logging library debate later.

---

## Sign-off

Reply **"charter approved"** (or with edits) and I will:
1. Clone the Ruby reference to `D:\Github\html2rss_ruby_ref` for spec-reading only.
2. `git init` in `D:\Github\HTML2RSS`, write `.gitignore`, `go.mod`, an empty layout per above.
3. Implement V1 (auto-discovery happy path) first, end-to-end, in the smallest slice that runs in Docker.
4. Demonstrate V1 to you before adding V2 (manual selectors).

Nothing in the repo or filesystem changes before then.
