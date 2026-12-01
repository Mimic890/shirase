# Configuration

One YAML file, mounted read-only at `/config/config.yml`. Every key has a default except the four required ones. Any key can also be supplied through an environment variable, which wins over the file - that is how secrets and per-container tweaks work in Docker.

## Precedence

```
env var  >  config.yml  >  built-in default
```

Secrets are never written into the file. The file names the variable, or a file
holding the value - the variable wins when both resolve:

```yaml
jellyfin:
  api_key_env: SHIRASE_JELLYFIN_API_KEY
  api_key_file: /run/secrets/jellyfin_api_key
mail:
  password_env: SHIRASE_SMTP_PASSWORD
  password_file: /run/secrets/smtp_password
```

The file form exists because a password containing `$` is silently mangled on its
way through an environment variable in more than one orchestrator - docker compose
expands it while reading `.env`.

```yaml
jellyfin:
  api_key_env: SHIRASE_JELLYFIN_API_KEY
mail:
  password_env: SHIRASE_SMTP_PASSWORD
```

## `jellyfin`

| key | default | notes |
| --- | --- | --- |
| `url` | - **required** | base URL, no trailing slash |
| `api_key_env` | `SHIRASE_JELLYFIN_API_KEY` | name of the variable holding the key |
| `api_key_file` | `""` | one-line file with the key, used when the variable is unset |
| `api_key` | `""` | inline fallback, ignored when either of the above resolves |
| `library_ids` | `[]` | scan only these library ids; empty = every custom library (no collection type), which is where a curated anime library usually lives |
| `genre` | `""` | optional single genre filter; empty keeps every series. Jellyfin returns genres in the server's language ("мультфильм" on a Russian server), so a hardcoded "Anime" silently matches nothing |
| `timeout` | `30s` | per-request timeout |

The key only needs read access. `shirase` calls `/Items`, `/Shows/{id}/Episodes` and `/System/Info`, and nothing else.

## `anilist`

| key | default | notes |
| --- | --- | --- |
| `url` | `https://graphql.anilist.co` | public endpoint, no key |
| `cache_ttl` | `24h` | how long a response is reused from the store |
| `min_interval` | `750ms` | spacing between requests; AniList allows 90 per minute |

## `mapping`

The id map that turns a Jellyfin TMDB/TVDB id into AniList ids and season numbers.

| key | default | notes |
| --- | --- | --- |
| `url` | `https://raw.githubusercontent.com/Fribb/anime-lists/master/anime-list-full.json` | source file, ~7 MB |
| `refresh` | `720h` | re-download interval; a `304 Not Modified` costs nothing |
| `path` | `/state/anime-list-full.json` | local copy, survives restarts |

The map is downloaded on first run and refreshed on schedule. If the download fails the previously stored copy is used; if there is no copy at all, the run degrades to AniList title search and says so in the log.

## `database`

| key | default | notes |
| --- | --- | --- |
| `path` | `/state/shirase.db` | must be on a writable volume |

Deleting the file is safe: it is a cache plus an event log, rebuilt by the next `sync` and `check`.

## `match`

| key | default | notes |
| --- | --- | --- |
| `min_confidence` | `0.85` | below this a title is stored as ambiguous |

## `schedule`

Cron expressions in the container's local time.

| key | default | notes |
| --- | --- | --- |
| `sync` | `0 21 * * *` | reread the library from Jellyfin |
| `check` | `10 21 * * *` | compare stored titles with AniList |
| `digest` | `0 9 * * *` | send pending events |

`sync` and `check` are separate jobs on purpose. The check reads owned episode
counts from the database and only talks to AniList, so a powered-off media server
costs freshness of the library, not alerts: the check and the digest still run.

To send immediately on every event instead of on a schedule, set `digest` to the
same value as `check`, or run `shirase run --once` from an external scheduler.

## `digest`

| key | default | notes |
| --- | --- | --- |
| `locale` | `ru` | `ru` or `en`; untranslated keys fall back to English |
| `max_titles` | `40` | per-email cap, the rest ships next time |
| `base_url` | `""` | Jellyfin web base, enables "open in Jellyfin" links |
| `subject_prefix` | `[shirase]` | email subject prefix |
| `include_announcements` | `true` | show "announced, no date yet" separately |

## `mail`

Plain SMTP. Any server works - a self-hosted one, a hosted provider, a local catcher in tests. No provider-specific options exist on purpose.

| key | default | notes |
| --- | --- | --- |
| `host` | - **required** | SMTP host |
| `port` | `465` | 465 with `implicit`, 587 with `starttls` |
| `tls` | `implicit` | `implicit`, `starttls` or `none` |
| `username` | `""` | empty = no authentication |
| `password_env` | `SHIRASE_SMTP_PASSWORD` | variable holding the password |
| `password_file` | `""` | one-line file with the password |
| `password` | `""` | inline fallback |
| `from` | - **required** | `Name <addr>` or bare address |
| `to` | - **required** | list of recipients |

### Examples

Self-hosted, implicit TLS:

```yaml
mail:
  host: mail.example.com
  port: 465
  tls: implicit
  username: shirase@example.com
  password_env: SHIRASE_SMTP_PASSWORD
  from: "shirase <shirase@example.com>"
  to: [admin@example.com]
```

Local catcher for development (no auth, no TLS):

```yaml
mail:
  host: localhost
  port: 1025
  tls: none
  from: "shirase <dev@localhost>"
  to: [dev@localhost]
```

## `log`

| key | default | notes |
| --- | --- | --- |
| `level` | `info` | `debug`, `info`, `warn`, `error` |
| `format` | `text` | `text` or `json` for log collection |

## Environment variables

| variable | overrides |
| --- | --- |
| `SHIRASE_CONFIG` | path to the file (default `/config/config.yml`) |
| `SHIRASE_JELLYFIN_URL` | `jellyfin.url` |
| `SHIRASE_JELLYFIN_API_KEY` | `jellyfin.api_key` |
| `SHIRASE_JELLYFIN_LIBRARY_IDS` | `jellyfin.library_ids`, comma separated |
| `SHIRASE_DB_PATH` | `database.path` |
| `SHIRASE_SMTP_HOST` | `mail.host` |
| `SHIRASE_SMTP_PORT` | `mail.port` |
| `SHIRASE_SMTP_TLS` | `mail.tls` |
| `SHIRASE_SMTP_USERNAME` | `mail.username` |
| `SHIRASE_SMTP_PASSWORD` | `mail.password` |
| `SHIRASE_MAIL_FROM` | `mail.from` |
| `SHIRASE_MAIL_TO` | `mail.to`, comma separated |
| `SHIRASE_SCHEDULE_SYNC` | `schedule.sync` |
| `SHIRASE_SCHEDULE_CHECK` | `schedule.check` |
| `SHIRASE_SCHEDULE_DIGEST` | `schedule.digest` |
| `SHIRASE_DIGEST_LOCALE` | `digest.locale` |
| `SHIRASE_LOG_LEVEL` | `log.level` |

## Validation

Startup fails fast with a readable list of every problem: missing required keys, a port out of range, an unknown TLS mode, a cron expression that does not parse, `max_titles` below one. No partial start.
