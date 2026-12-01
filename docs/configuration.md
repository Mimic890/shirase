# Configuration

One YAML file, mounted read-only at `/config/config.yml`. Every key has a default except the four required ones. Any key can also be supplied through an environment variable, which wins over the file - that is how secrets and per-container tweaks work in Docker.

## Precedence

```
env var  >  config.yml  >  built-in default
```

Secrets are never written into the file. The file names the variable:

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
| `api_key` | `""` | inline fallback, ignored when the variable resolves |
| `library_ids` | `[]` | scan only these library ids; empty = all |
| `anime_genre` | `Anime` | genre filter used when `library_ids` is empty |
| `timeout` | `30s` | per-request timeout |

The key only needs read access. `shirase` calls `/Items`, `/Shows/{id}/Episodes` and `/System/Info`, and nothing else.

## `anilist`

| key | default | notes |
| --- | --- | --- |
| `url` | `https://graphql.anilist.co` | public endpoint, no key |
| `cache_ttl` | `24h` | how long a response is reused from the store |
| `min_interval` | `750ms` | spacing between requests; AniList allows 90 per minute |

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
| `check` | `0 4 * * *` | Jellyfin sync and AniList scan |
| `digest` | `0 9 * * 1` | send pending events |

To send immediately on every event instead of on a schedule, set `digest` to the same value as `check` or run `shirase run --once` from an external scheduler.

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
| `SHIRASE_SCHEDULE_CHECK` | `schedule.check` |
| `SHIRASE_SCHEDULE_DIGEST` | `schedule.digest` |
| `SHIRASE_DIGEST_LOCALE` | `digest.locale` |
| `SHIRASE_LOG_LEVEL` | `log.level` |

## Validation

Startup fails fast with a readable list of every problem: missing required keys, a port out of range, an unknown TLS mode, a cron expression that does not parse, `max_titles` below one. No partial start.
