# Stack and versions

Pinned once, updated only by intention or by Dependabot. Never guess a version from memory - check first:

```sh
curl -s https://go.dev/VERSION?m=text                      # latest Go
curl -s https://proxy.golang.org/<module>/@latest          # latest module
curl -s "https://hub.docker.com/v2/repositories/library/<image>/tags?page_size=25" | jq -r '.results[].name'
```

## Runtime

| component | version | why |
| --- | --- | --- |
| Go | 1.27.4 | `go.mod` pins it; CI reads the same file |
| Alpine (runtime image) | 3.24 | small base, still has a shell for debugging |
| Go image (build stage) | 1.27-alpine | matches the toolchain |

## Direct dependencies

Four modules, on purpose. A service this size should not have more.

| module | version | role |
| --- | --- | --- |
| `modernc.org/sqlite` | v1.64.0 | SQLite without cgo, keeps `CGO_ENABLED=0` |
| `github.com/wneessen/go-mail` | v0.8.2 | MIME building, TLS modes, proper headers; added with the mailer in M3 |
| `go.yaml.in/yaml/v3` | v3.0.6 | config parsing (current home of `yaml.v3`) |
| `github.com/robfig/cron/v3` | v3.0.1 | schedules from the config file |

## Test-only

| module | version | role |
| --- | --- | --- |
| `github.com/stretchr/testify` | v1.12.1 | assertions; stdlib `testing` for everything else |

## External data

Not a dependency, a data file, but the design leans on it:

| source | size | role |
| --- | --- | --- |
| `Fribb/anime-lists` → `anime-list-full.json` | ~7 MB | TMDB/TVDB/AniDB/MAL/AniList ids plus per-numbering season numbers |

Downloaded to `/state`, refreshed monthly, `If-None-Match` honoured. A missing
copy degrades to title search; a stale copy is still far better than heuristics.

Everything else is the standard library: `net/http` for both clients, `log/slog` for logging, `html/template` for the email, `embed` for templates and translations.

## Deliberate omissions

| not used | why |
| --- | --- |
| web framework (chi, gin, echo) | `http.ServeMux` with method patterns is enough for two clients |
| ORM (gorm, sqlx) | hand-written SQL against a five-table schema; fewer surprises |
| config library (viper) | one `yaml.Unmarshal` and a `Validate` method |
| scheduler library beyond cron | robfig/cron is the smallest thing that parses cron expressions |
| retry library | one loop with `Retry-After` handling |
| mail provider SDKs | SMTP is universal; a provider SDK locks the service to one vendor |

## Upgrade policy

- Dependabot opens weekly PRs: Go modules (minor and patch grouped into one PR), GitHub Actions, Docker base images.
- A major-version bump is applied by hand after reading the changelog, not automatically.
- Base image bumps are merged only when CI builds the image successfully.
- `go.mod` records the toolchain; do not downgrade to an older Go to satisfy a dependency.
