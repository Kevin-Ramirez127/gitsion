# gitsion

A small self-hosted feed for the GitHub repositories you care about. Track a
repository once and see its **latest pushes, pull requests and issues** in one
newest-first stream.

The dashboard is intentionally public: viewing requires no login and no account.
Only administrators can add, remove, refresh or sync repositories. The main feed
is read-only; repository management happens at `/admin`. Set `ADMIN_TOKEN` to
enable those actions; leave it empty and the instance is read-only. GitHub access
uses the public API by default; an optional personal access token raises the rate
limit. Private repositories are never tracked.

- **Backend:** Go, standard-library HTTP, MongoDB
- **Frontend:** Astro 7 with the Node adapter (SSR), no UI framework
- **Data:** GitHub REST API snapshots cached in MongoDB, refreshed in the background

## Features

- Track public repositories by `owner/name`, `github.com/owner/name` or a full URL.
- Public read-only dashboard with no viewer accounts; adding, removing, refreshing and syncing require an admin token and happen at `/admin`.
- Private repositories are rejected, even when `GITHUB_TOKEN` can see them.
- Activity feed of pushes, pull requests and issues across tracked repositories, newest-first inside each group, with actor avatars, labels, relative times and a show-all view.
- Pushes use the actual actor, ref and timestamp from GitHub repository activity,
  including force pushes. Each sync reads the latest 100 activity records.
  Unattributed records are omitted; older snapshots gain push history on their
  next successful sync.
- PR merges use the actor of the matching GitHub merge activity. Updates and
  closures without a known actor use neutral wording; in the person view they
  appear under “Other activity” instead of the original author's name.
- The feed and open-PR repository count inspect all cached pull requests.
- Dedicated issues page with multi-select status and tag filters. The status tags sit at the start of the Tags group, tag options narrow to the issues that still match, and multiple selected tags must all be present. Separate open and closed sections keep ten-item pages with newer/older navigation.
- Dedicated pull request page with separate open and closed/merged sections, ten-item pages and newer/older navigation.
- Project-oriented feed by default, grouping activity by repository; switch to a person-oriented view that groups the same activity by actor.
- Project groups collapse automatically: a project with no activity today shows only its newest activity, and any project with more than five activities shows the five newest. “Show more” expands the rest in place.
- Always-visible search bar that matches project names, owners and cached contributors. Search combines with the feed filters and updates the dashboard in place.
- Compact ranking of captured activity, with proportional bars and exact repository filters. Rolling 7-day (default), 30-day and all-captured views apply to both the feed and ranking, before the display limit.
- Feed filters for activity type and issue labels, plus an owner filter. Both sections start collapsed and remember their open state across in-place updates. Links carry the active filters so they can be combined.
- Repository detail page with the latest PR (open/merged/closed), up to 10 tags, open issues with labels, owner card and repository facts.
- Background visibility checks every 15 minutes with a token, 30 minutes without one. Inactive repositories fetch full snapshots less often; manual refresh and “Sync all” bypass that schedule.
- Temporary GitHub failures keep the previous good snapshot. A repository-level `404` or non-public visibility hides it until a successful public refresh; hidden records are rechecked automatically.
- Feed aggregation, filtering, period windows, ranking and sorting happen once on the Go backend. The Cloudflare Worker renders a compact, pre-filtered page, and clean public HTML routes are cached in the edge Cache API for 30 seconds, keeping Worker CPU per request in the low milliseconds instead of parsing the full repository snapshot on every request. The backend keeps the public repositories and the sorted feed in memory and drops them whenever a repository is tracked, untracked or synced, so reads between writes do not touch MongoDB. This assumes a single backend process writes to the database.
- Empty, stale, 404 and backend-unreachable states are handled in the UI.
- Search-engine ready: canonical URLs, Open Graph, Twitter Cards and JSON-LD generated with [easeo](https://github.com/emiliano-go/easeo), plus dynamic `robots.txt` and `sitemap.xml` covering every tracked repository.
- Bulk-import every repository from a GitHub organization/user profile, or from a JSON list, with the interactive `./import` script; `--prune` also untracks what that source does not list.

## Feed views and filters

The dashboard groups the newest-first stream in one of two ways:

| View | Query | Groups by |
| --- | --- | --- |
| By project (default) | `/` | Repository, ordered by each repository's latest activity |
| By person | `/?view=user` | Actor, ordered by each actor's latest activity |

Inside a group, activities stay newest-first. The same filters work in both views:

| Filter | Query | Effect |
| --- | --- | --- |
| Search | `?q=astro` | Matches repository name, owner or a cached contributor login. Space-separated terms must all match. |
| Owner | `?owner=acme` | Limits the feed and stats to one tracked owner. |
| Period | `?period=7d`, `?period=30d`, `?period=all` | Rolling 7-day (default) or 30-day window, or all captured items. Applies to the feed, activity count and ranking; open-issue and open-PR cards still describe current cached state. Invalid values use 7 days. |
| Repository | `?repo=acme/project` | Limits the feed and stats to that exact repository, case-insensitively. Click a ranking bar to select it; click again or use “Clear repository filter” to remove it. |
| Activity type | `?kind=push`, `?kind=pull`, `?kind=issue` | Repeat the parameter to select several kinds; omit it for all. |
| Issue label | `?label=bug` | Keeps only issue activities carrying any selected label. |
| Page | `?page=2` | Shows the next 100 activities. The backend computes the filtered feed, counts and labels before slicing, so each page stays cheap. |

Filters combine, for example `/?q=astro&view=user&kind=issue&label=bug`. The
owners and filter sections start collapsed; the filter summary still shows the
matching activity count. Each chip shows how many activities it matches and
clears with a second click, and a search for a contributor also narrows the feed
to that contributor's repositories.

The activity ranking sits between the summary cards and feed controls. It follows
search, owner, activity-type and label filters, and keeps the other matching
repositories visible when one is selected. Its counts describe the activity
currently available in cached snapshots rather than a complete event history.
Counts combine push events with the latest state of each pull request or open
issue. They do not measure productivity. A time window filters the timestamps of
captured items; it cannot recover events that have already left GitHub's bounded
activity page or a previous snapshot. Historical completeness would require a
separate event store with deduplication and explicit collection coverage.

## SEO and indexing

Set `SITE_URL` to the public origin in production:

```bash
SITE_URL=https://gitsion.example.com
```

The frontend then exposes:

| Endpoint | Contents |
| --- | --- |
| `/robots.txt` | Allows the public pages, blocks `/admin`, `/api/` and `/healthz`, and points at the sitemap. |
| `/sitemap.xml` | The dashboard, `/issues`, `/pulls` and one URL per tracked repository, with `lastmod` timestamps from the cached snapshot. |

Every page gets a canonical URL, a length-clamped title and description, robots
directives, Open Graph and Twitter Card tags, and JSON-LD from
[easeo](https://github.com/emiliano-go/easeo). The dashboard is a `WebSite`
schema with a search action; issues and pull requests are `CollectionPage`;
repository pages are `WebPage` plus `BreadcrumbList`.

Filtered, paginated and transient views (`?q=`, `?owner=`, `?repo=`, `?kind=`, `?label=`,
`?view=`, `?show=`, `?tag=`, `?open=`, `?closed=` and flash messages) canonicalize
to the clean page and emit `noindex,follow`, so crawlers see one URL per
document. `/admin` and the custom 404 page are `noindex,nofollow`.

`SITE_OG_IMAGE` overrides the default `1200×630` social preview at `/og.png`,
and `SITE_TWITTER` adds a `twitter:site` handle. When `SITE_URL` is set at build
time, the Astro integration also writes a deterministic SEO contract to
`dist/client/.easeo/contract.json` for CI validation.

## Quick start (Docker)

```bash
cp .env.example .env      # optional; everything already works without it
# To manage repositories, generate an admin token and put it in .env:
#   openssl rand -base64 48
docker compose up --build -d
```

Open <http://localhost:4321> to read the feed. The main dashboard is read-only.
Without `ADMIN_TOKEN` the whole instance is read-only. To manage repositories,
open <http://localhost:4321/admin>, sign in with `ADMIN_TOKEN`, and add public
repositories or start a full sync there. A repository's detail page also offers
refresh and remove controls once you are signed in.

The compose stack runs three services:

| Service | Address | Notes |
| --- | --- | --- |
| frontend | `http://localhost:4321` | Public activity feed, SSR, proxies form actions |
| backend | `http://127.0.0.1:8080` | JSON API, bound to loopback on the host |
| mongo | `mongodb://127.0.0.1:27017` | Persistent `gitsion_mongo-data` volume |

Useful commands:

```bash
make help          # list targets
make up            # build + start the full stack
make logs          # follow logs
make down          # stop the stack
make test          # Go, importer, frontend unit/SSR tests and Astro type checks
```

## Production: Workers frontend + VPS backend

The live instance at `gitsion.librecourse.uy` runs the frontend on Cloudflare
Workers and keeps the backend and MongoDB on the VPS. Astro 7's Cloudflare
adapter no longer supports Cloudflare Pages, so the frontend is deployed as a
Worker with static assets.

1. **Backend and Mongo on the VPS.** Copy the repository to the server and run
   the VPS compose file. It joins the existing `traefik_net` and is routed at
   `api.gitsion.librecourse.uy`; neither Mongo nor the backend publishes a host
   port.

   ```bash
   rsync -az --delete --exclude .git --exclude node_modules \
     --exclude frontend/dist ./ deploy@vps:~/gitsion/
   ssh vps 'cd ~/gitsion && cp deploy/vps/.env.example deploy/vps/.env'
   # fill in ADMIN_TOKEN (openssl rand -base64 48) and optional GITHUB_TOKEN
   ssh vps 'cd ~/gitsion && docker compose -f deploy/vps/docker-compose.yml up -d --build'
   ```

   Add a proxied `A` record for `api.gitsion` pointing at the VPS; Traefik
   obtains the certificate through its existing Let's Encrypt resolver.

2. **Frontend on Cloudflare Workers.**

   ```bash
   cd frontend
   npm install
   SITE_URL=https://gitsion.librecourse.uy npm run build
   npx wrangler deploy
   npx wrangler secret put ADMIN_TOKEN      # same value as the VPS
   npx wrangler secret put SESSION_SECRET   # openssl rand -base64 48
   ```

   `frontend/wrangler.jsonc` declares the `gitsion.librecourse.uy` custom
   domain, so wrangler creates that DNS record itself. `BACKEND_URL`,
   `SITE_URL`, the LibreCourseUY `SITE_*`/`HERO_*` copy and the `THEME_*`
   palette are plain runtime variables in the same file.

   easeo's runtime is a native napi module that `workerd` cannot load, so the
   Worker uses `frontend/src/lib/easeo-lite.ts` for request-time SEO payloads.
   The build-time `@easeo/astro` integration still runs in Node and can emit the
   SEO contract when `SITE_URL` is set.

3. **Verify.**

   ```bash
   curl -s https://api.gitsion.librecourse.uy/healthz
   curl -s https://gitsion.librecourse.uy/healthz
   ```

   Then open `https://gitsion.librecourse.uy/admin` and sign in with
   `ADMIN_TOKEN` to add repositories.

## Local development

Prerequisites: Go 1.27+, Node 24+, Docker (for MongoDB).

```bash
cp .env.example .env
cp frontend/.dev.vars.example frontend/.dev.vars
make mongo         # MongoDB on localhost:27017
make backend       # terminal 1: API on :8080
make frontend      # terminal 2: Astro on :4321
```

`make backend` reads the root `.env`. `make frontend` runs Astro in the
Cloudflare `workerd` runtime, so the frontend reads `frontend/.dev.vars`
(`BACKEND_URL`, `ADMIN_TOKEN`, `SESSION_SECRET`); keep `ADMIN_TOKEN` equal on
both sides. Production uses the same values as wrangler secrets and VPS
environment variables instead.

The backend reads `.env` from the current directory or one level up (without
overriding real environment variables). `BACKEND_URL` defaults to
`http://localhost:8080` for the frontend.

### Environment

| Variable | Default | Purpose |
| --- | --- | --- |
| `ADMIN_TOKEN` | empty | Enables adding/removing repositories and admin login. Empty = read-only. Generate with `openssl rand -base64 48`. |
| `SESSION_SECRET` | derived from `ADMIN_TOKEN` | Optional HMAC key for the admin session cookie. Sessions are also bound to `ADMIN_TOKEN`, so rotating either signs out all admins. |
| `GITHUB_TOKEN` | empty | Optional fine-grained PAT. Raises 60 → 5,000 requests/hour. Private repositories are not tracked. |
| `GITHUB_API_URL` | `https://api.github.com` | GitHub Enterprise or test server. |
| `SYNC_INTERVAL` | `15m` with token, `30m` without | Background refresh cadence. Minimum `1m`. |
| `SYNC_CONCURRENCY` | `3` | Repositories synced in parallel (1–10). |
| `MONGODB_URI` | `mongodb://localhost:27017` | MongoDB connection string. Compose overrides it. |
| `MONGODB_DB` | `gitsion` | Database name. |
| `PORT` | `8080` | Backend listen port. |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error`. |
| `BACKEND_URL` | `http://localhost:8080` | Frontend → backend URL (server-side only). |
| `FRONTEND_PORT` | `4321` | Host port published by Docker Compose. |
| `SITE_NAME` | `gitsion` | Brand name in the header, footer and page titles. |
| `SITE_TITLE` | `<SITE_NAME> · <SITE_TAGLINE>` | Default document title. |
| `SITE_DESCRIPTION` | built-in description | Default meta description. |
| `SITE_TAGLINE` | `GitHub activity feed` | Header tagline and default title suffix. |
| `SITE_URL` | request origin | Public origin used for canonical links, `robots.txt` and `sitemap.xml`. Set it in production. |
| `SITE_OG_IMAGE` | `/og.png` | Absolute `1200×630` social preview image. |
| `SITE_TWITTER` | empty | Optional Twitter/X handle for `twitter:site`, including `@`. |
| `HERO_TITLE` | `Everything that moved,\|newest first.` | Visible dashboard headline. Text after `\|` renders on a second line in the accent color. |
| `HERO_DESCRIPTION` | built-in intro | Visible dashboard intro paragraph. |
| `THEME_<TOKEN>` | built-in palette | Override a color in both themes. |
| `THEME_DARK_<TOKEN>` | built-in palette | Override a color in the dark theme. |
| `THEME_LIGHT_<TOKEN>` | built-in palette | Override a color in the light theme. |

Branding and palette overrides are read at runtime, so they can be changed by
restarting the frontend container. `THEME_<TOKEN>` is one of `BG`, `PANEL`,
`PANEL_2`, `PANEL_HOVER`, `BORDER`, `RULE_SOFT`, `TEXT`, `MUTED`, `FAINT`,
`ACCENT`, `ACCENT_SOFT`, `ON_STRONG`, `ON_ACCENT` or `PLACEHOLDER`. For example,
`THEME_ACCENT=#2563eb` recolors both themes, while `THEME_DARK_BG=#000000`
changes only dark mode.

### GitHub rate limits

A snapshot costs **at least 7 requests** (repository, pull requests, tags, open
issues, closed issues, top contributors and repository activity). Issue pages
also contain PRs, so the client reads additional pages until it has 100 actual
issues per state or reaches the end. Each background sweep first verifies
repository visibility: a repository whose full snapshot is not due costs one
metadata request. A newly observed push triggers an immediate full refresh
(one extra metadata request in that case). Full snapshots use 2x, 4x or 8x the
base interval after 1, 7 or 30 days without captured activity. Repositories with
no activity timestamps use 8x. Visibility checks keep the base cadence, including
for hidden records, so reduced polling does not delay privacy checks.

Without a token GitHub allows 60 requests/hour per IP. The 30-minute base cadence
only suits small instances; even metadata-only sweeps of 114 repositories would
cost 228 requests/hour. A PAT normally shares its user's 5,000 requests/hour
budget with other applications. For 114 active repositories and a 15-minute
interval, the minimum is `114 × 7 × 4 = 3,192 requests/hour`, before additional
pagination, manual refreshes and tracking. These are estimates, not deployment
measurements.

Sync completion logs include `duration`, `forced`, `synced`,
`github_requests_total` (HTTP attempts since process start), and, when GitHub
provides quota headers, `github_rate_limit`, `github_rate_remaining` and
`github_rate_reset`. Background `synced` includes successful metadata-only checks.
Use these logs to measure real consumption and remaining headroom. The client
reserves known remaining quota across concurrent requests and stops outbound
requests until reset when it is exhausted. Primary and secondary rate-limit
responses honor `Retry-After`/`X-RateLimit-Reset`, with a one-minute fallback.

## Bulk import

`./import` lists repositories from a GitHub organization/user profile and tracks
the ones you pick. It needs a running backend (`make backend` or
`docker compose up`) and Node 22+. Because imports are writes, `ADMIN_TOKEN` must
be set in the environment or `.env`; private and internal repositories are skipped.

```bash
./import https://github.com/withastro
./import https://github.com/orgs/astral-sh/repositories --dry-run
./import @withastro --select 1,3-5
./import repos.json --all
./import --json repos.json --all
./import --json '["withastro/astro", "astral-sh/ruff"]' --all
./import repos.json --prune --dry-run
./import repos.json --all --prune --yes

# Through make:
make import ARGS="https://github.com/withastro"
```

For a profile, the script first asks whether to import **all** repositories.
Answer no to choose individual numbers or ranges such as `1,3-5`. Already
tracked repositories are skipped. `--all` and `--select` make it
non-interactive; `--dry-run` only shows the table.

`--prune` reconciles in the other direction: after importing, it untracks the
tracked repositories that the source does not list. It prints them and asks
before removing anything, and answering no lets you pick individual ones.
`--yes` skips that question for unattended runs, and `--dry-run` only lists
them.

- A profile only decides for the repositories it owns, so
  `./import @withastro --prune` never touches another owner's repositories.
- A JSON list is taken as the complete set and decides for **every** tracked
  repository, including the ones that were added by hand.
- A repository that the list still names by a former name, because it was
  renamed or transferred on GitHub, is kept.
- An empty source, or a JSON list with an entry that cannot be read, never
  prunes.
- Hidden records are not returned by the API, so `--prune` does not see them.

The script loads `.env` from the current directory or its parent and honors
`BACKEND_URL`, `ADMIN_TOKEN`, `GITHUB_TOKEN` and `GITHUB_API_URL`. Without a
GitHub token only public repositories are listed. The backend also needs the same
`ADMIN_TOKEN` for the imported snapshots, otherwise the API is read-only.

`--json` (or a positional path ending in `.json`) accepts an array of repository
strings or GitHub-like objects, or an inline array. A top-level
`{"repositories": [...]}` object also works:

```json
[
  "withastro/astro",
  "https://github.com/withastro/starlight",
  { "full_name": "astral-sh/ruff", "description": "An extremely fast Python linter" }
]
```

Run `./import --help` for every option.

## API

All read routes are public JSON. Mutating routes require
`Authorization: Bearer <ADMIN_TOKEN>`; without `ADMIN_TOKEN` they return
`403 writes_disabled`. The frontend calls this API server-side; form actions are
proxied through Astro so the browser never needs the backend URL or the token.

| Method | Path | Access | Description |
| --- | --- | --- | --- |
| `GET` | `/healthz` | public | Liveness + MongoDB ping. |
| `GET` | `/api/v1/repos?owner=acme` | public | Tracked repositories (optional owner filter). |
| `POST` | `/api/v1/repos` | admin | Track a public repo: `{"repository":"owner/name"}`. |
| `GET` | `/api/v1/repos/{owner}/{name}` | public | Full cached snapshot. |
| `DELETE` | `/api/v1/repos/{owner}/{name}` | admin | Stop tracking (idempotent, `204`). |
| `POST` | `/api/v1/repos/{owner}/{name}/refresh` | admin | Fetch a fresh snapshot (20s cooldown). |
| `POST` | `/api/v1/sync` | admin | Queue a full background sync (60s cooldown, `202`). |
| `GET` | `/api/v1/feed` | public | Pre-filtered, paginated dashboard feed plus aggregate counts and labels. |
| `GET` | `/api/v1/issues` | public | Filtered issue lists, tag counts and pagination for `/issues`. |
| `GET` | `/api/v1/pulls` | public | Paginated open and closed pull request lists for `/pulls`. |
| `GET` | `/api/v1/sitemap` | public | Compact repository metadata for `sitemap.xml`. |
| `GET` | `/api/v1/owners` | public | Owners derived from tracked repos, with counts. |
| `GET` | `/api/v1/admin/session` | admin | Verify an admin token (`204`). |

Example:

```bash
curl -X POST http://127.0.0.1:8080/api/v1/repos \
  -H "Authorization: Bearer $ADMIN_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"repository":"withastro/astro"}'
```

Errors use a consistent envelope:

```json
{"error":{"code":"repository_not_found","message":"..."}}
```

## Security

- **Public read, admin write.** No login is required to view the feed. `ADMIN_TOKEN` enables `/admin`, and the backend checks the same token on every mutation.
- **Read-only without a token.** If `ADMIN_TOKEN` is empty, the UI hides management controls and the API returns `403 writes_disabled`.
- **Only public repositories.** GitHub metadata is checked before any collections are fetched. Non-public visibility or a `404` from the repository metadata endpoint hides cached data from list, detail and owner reads. A `404` from a collection does not prove the repository is unavailable. Hidden and legacy non-public records are rechecked for recovery, without storing new non-public snapshots.
- **Token handling.** The browser submits the token once to the Astro server, which sets an `HttpOnly`, `SameSite=Strict`, 12-hour signed cookie. The token is never rendered into HTML or exposed to client-side JavaScript.
- **Put the frontend behind HTTPS** in production. The admin cookie uses `Secure` when the request arrives over HTTPS or `X-Forwarded-Proto: https`.
- **Keep the backend private.** Docker Compose binds it to `127.0.0.1:8080`; only the frontend should be reachable from the network.
- **Rotate credentials deliberately.** Change `ADMIN_TOKEN` to replace the backend credential and sign out every existing admin session. Rotating `SESSION_SECRET` also invalidates sessions without changing the backend token.

## How syncing works

- Tracking validates the repository against GitHub, rejects non-public repositories, and stores the first snapshot immediately.
- A tracker goroutine checks every tracked repository on the configured interval. Persisted `next_sync_at` schedules full snapshots adaptively; cheap metadata checks continue on each sweep. A changed push timestamp or newly restored public visibility triggers a full refresh. Manual refresh and “Sync all” always request full snapshots. Concurrent checks and refreshes of the same repo are collapsed with `singleflight`.
- Each snapshot stores repository metadata, up to 100 pull requests (open and closed/merged), the latest updated PR, up to 10 tags, up to 100 open and 100 closed issues (pull requests filtered out) and the top 100 contributors. Open-item count comes from GitHub and includes PRs.
- If a temporary sync fails, the last successful snapshot remains visible while `syncError` and `lastSyncAttempt` are updated.
- If repository metadata reports non-public visibility or a `404`, the cached record is quarantined with a persisted `hidden` flag. A `404` means unavailable, not confirmed private. Hidden records remain eligible for automatic checks; only a complete successful public snapshot clears quarantine. The previous good data and tracking date are preserved. New non-public collections are never fetched or stored.
- GitHub answers a renamed or transferred repository under its new name. The tracked record follows it on the next check, keeping its tracking date; when the new name is already tracked, the record under the old name is dropped as a duplicate.
- MongoDB has a unique index on the normalized `owner/name`, so case variants cannot be tracked twice.

## Project layout

```
backend/
  cmd/server/             entrypoint, graceful shutdown
  internal/api/           routes, handlers, logging/recovery middleware
  internal/config/        env parsing and .env helper
  internal/github/        GitHub REST client + fixtures tests
  internal/model/         domain/BSON/JSON types
  internal/service/       track, untrack, refresh, background sync
  internal/store/         Mongo implementation + integration test
frontend/
  src/pages/              feed, issues, pull requests, detail page, admin login, robots.txt, sitemap.xml, 404, form-action proxies
  src/components/         activity feed, forms, panels, tags, issues, icons
  src/lib/                typed API client, runtime branding/theme config, easeo SEO builder, auth/session helper and formatting helpers
  src/middleware.ts       session state + security headers (mutation guards live in src/lib/admin.ts)
  public/                 favicon, Open Graph image, confirmation and in-place feed scripts
import                    interactive bulk importer (Node, no dependencies)
test/                     importer tests against a fake gitsion and GitHub API
docker-compose.yml
```

## Testing

The [CI workflow](.github/workflows/ci.yml) runs on pull requests, pushes to
`main` and manual dispatch. It checks Go formatting, vet, unit tests with the
race detector and MongoDB-backed integration tests, plus frontend unit tests,
Astro type checks, the production Cloudflare build, Node SSR integration
tests and the importer tests. It uses read-only repository permissions and
requires no application secrets or live GitHub data.

```bash
make test
# or individually
cd backend && go test ./...
node --test test/*.test.mjs
cd frontend && npm test && npm run check && npm run test:integration
```

The importer tests run `./import` against a local server that plays both the
gitsion API and the GitHub API, and check what `--prune` untracks and what it
must leave alone.

The frontend integration suite builds with the Node adapter (`ASTRO_ADAPTER=node`)
and starts the SSR server against a local fake backend. It checks administrative
URL aliases, signed sessions, cross-site requests, read-only mode and the
rendered activity feed without using GitHub or MongoDB.

Mongo-backed store tests are opt-in:

```bash
cd backend
MONGODB_TEST_URI=mongodb://localhost:27017 \
  go test -tags=integration ./internal/store/...
```

## Notes and limits

- **Public dashboard, protected management.** Anyone who can reach the dashboard can read it. The main feed has no write controls; only holders of `ADMIN_TOKEN` can change the tracked list from `/admin` or a repository detail page.
- **Private repositories are not supported.** A `GITHUB_TOKEN` can raise the rate limit, but repositories whose visibility is not public are rejected and never shown.
- Only the repository owner/org and top contributors (up to 100, used for search) are stored; there is no full collaborator or permission model.
- Tags are the first 10 returned by GitHub's tags endpoint; GitHub does not expose tag dates there.
- The feed is built from cached snapshots: attributed pushes from the latest 100 repository activity records, all cached pull requests, and cached open issues. Merge actors are available only when their matching activity is still in that window; other unknown actors remain unattributed. It defaults to the last 7 days with a 100-item display cap, grouped by project. `?period=30d` widens the time window, `?period=all` removes it, `?view=user` groups by actor and `?page=N` walks older 100-activity pages.
- The issues page (`/issues`) lists open and closed issues across tracked repositories. Status and tag filters share one multi-select Tags group: the status tags stay at the start, tag options narrow to the tags still present on the matching issues, and selecting several tags shows only issues that carry all of them. Each section shows ten items with newer/older navigation; the cache holds up to 100 open and 100 closed issues per repository.
- The pull request page (`/pulls`) lists open and closed/merged pull requests across tracked repositories, with the same ten-item sections. The cache holds up to 100 pull requests per repository.
- Issue lists on repository pages show cached open issues; the “open items” metric is GitHub's count and includes pull requests.
- No webhooks, complete event history or multi-user accounts. The API reads cached snapshots; background sync plus manual refresh keeps them current. A new issue or PR on an otherwise idle repository may take up to 8x the base interval to appear; new pushes are detected on the next metadata check.
