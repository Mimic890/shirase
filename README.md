# shirase

**A self-hosted notifier for anime libraries.** It reads what you already own in Jellyfin, follows every title on AniList, and mails you when a new season or episode appears. Nothing else.

No account, no manual list, no automation of your downloads. Your library is the list.

## The gap it fills

A large anime library has one chronic problem: you find out about a second season long after it aired. Generic trackers need the same metadata typed in twice and die quietly; TV-style automation tools are wrong about anime numbering and misidentify half the library.

`shirase` does exactly one thing: **tells you that something new exists for something you have.**

## What it does

- **Read-only towards Jellyfin.** It never writes, moves, renames or deletes anything. A bug here cannot damage the library.
- **Target-agnostic delivery.** Plain SMTP with implicit TLS, STARTTLS or no TLS. Any mail server works: stalwart, postfix, a hosted provider, a local catcher for testing. No provider SDK, no API keys for mail.
- **Deterministic identification.** TMDB/TVDB ids are resolved through a published id map, not by guessing from titles - which matters when the library is titled in a non-English language. Fuzzy search is only a fallback for titles the map has not caught up with.
- **Sequel-aware.** A finished show has no "next episode". Continuations are found through the map's season numbers and `SEQUEL` relations, so an *announcement* is an event, not a gap.
- **Remembers what it told you.** Events are stored before delivery; a failed send retries instead of vanishing, and nothing is reported twice.
- **One email per period.** HTML plus plain text, readable on a phone.

## How it works

```
Jellyfin ──owned series + episodes──┐
                                    ▼
                              matcher ──► AniList (chain of seasons)
                                    │              │
                                    └──────┬───────┘
                                           ▼
                                    tracker (pure diff)
                                           │
                                     new events → SQLite
                                           │
                                      digest → SMTP
```

Jellyfin and AniList are the sources of truth. The database is a cache and an event log, never an authority: if it disagrees with them, they win.

Details: [docs/architecture.md](docs/architecture.md).

## Configuration

One YAML file, every key documented in [config/config.example.yml](config/config.example.yml) and [docs/configuration.md](docs/configuration.md). Secrets come from the environment by variable name, never inline.

```yaml
jellyfin:
  url: https://media.example.com
  api_key_env: SHIRASE_JELLYFIN_API_KEY

mail:
  host: smtp.example.com
  port: 465
  tls: implicit
  username: shirase@example.com
  password_env: SHIRASE_SMTP_PASSWORD
  from: "shirase <shirase@example.com>"
  to: [you@example.com]

schedule:
  sync: "0 21 * * *"     # reread the library
  check: "10 21 * * *"   # compare with AniList
  digest: "0 9 * * *"    # send what is new
```

## Running

```sh
git clone https://github.com/Mimic890/shirase.git
cp config/config.example.yml config/config.yml   # then edit

# secrets as files, one line each
mkdir -p secrets
printf '%s' 'your-jellyfin-api-key' > secrets/jellyfin_api_key
printf '%s' 'your-smtp-password'    > secrets/smtp_password
chmod 600 secrets/*

docker compose up -d --build
docker compose logs -f
```

Point `jellyfin.api_key_file` and `mail.password_file` at `/run/secrets/...`,
where `compose.yml` mounts that directory. Files are used because a password
containing `$` does not survive an environment variable in compose.

The image is also published as `ghcr.io/mimic890/shirase:latest` on every `v*`
tag. State lives in `./state` (a bind mount, so it is part of any normal backup).

## Commands

| command | what it does |
| --- | --- |
| `shirase run` | scheduler: check and digest (default) |
| `shirase run --once` | one full cycle, then exit |
| `shirase sync` | re-read the Jellyfin library |
| `shirase check` | re-read AniList, record new events |
| `shirase digest` | send pending events |
| `shirase pending` | print pending events without sending |
| `shirase match list` | titles that need a manual match |
| `shirase match set <jellyfin-id> <anilist-id>` | pin a match |

## Design decisions

- **Go, one static binary, no cgo.** SQLite through `modernc.org/sqlite`.
- **Two outbound integrations only:** your Jellyfin and public AniList. No telemetry, no third party.
- **The interesting logic is a pure function** over plain structs, so it is tested without a server or a network.
- **Events are the unit of truth**, not emails.

## Status

Feature-complete for daily use: it reads the library, identifies every title,
compares it with AniList and mails a digest. Running on a real 112-title library.
See [docs/roadmap.md](docs/roadmap.md).

## License

MIT
