# AGENTS.md

Rules for anyone - human or agent - writing code in this repository. Read this before the first edit.

## What this project is

A self-hosted service that reads an anime library from Jellyfin, follows those titles on AniList, and emails the owner when a new season or episode exists. One job, done well.

**It is not** a downloader, a renamer, a transcoder, an artwork manager, an `*arr` replacement, a general TV tracker, or a "media orchestrator". Requests in that direction are out of scope by design, not by missing time.

## Read first

1. `README.md` - what it does and why.
2. `docs/architecture.md` - data flow, domain model, algorithm.
3. `docs/stack.md` - versions. Do not guess a version from memory.
4. `docs/structure.md` - where code goes.
5. `docs/configuration.md` - every key.
6. `docs/development.md` - build, test, release.

## Non-negotiable invariants

1. **Jellyfin is read-only.** No write, move, rename, delete or refresh request. Ever. A bug in this service must be incapable of damaging the library.
2. **Jellyfin and AniList outrank the database.** The database is a cache and an event log. If it disagrees with a source, the source wins and the database is corrected.
3. **Mail is plain SMTP.** No provider SDK, no provider-specific branch, no lock-in. All three TLS modes stay supported.
4. **No silent guesses in matching.** Below the confidence threshold a title is ambiguous and surfaced, never assumed.
5. **Secrets never enter the repository.** Configuration names an environment variable; the value comes from the environment at runtime.
6. **Events are persisted before delivery.** Nothing is sent directly from memory.

## Stack

Go 1.27.4, standard library first, four direct modules: `modernc.org/sqlite`, `github.com/wneessen/go-mail`, `go.yaml.in/yaml/v3`, `github.com/robfig/cron/v3`. Test-only: `testify`.

Adding a fifth dependency needs a written reason in the commit body. A web framework, an ORM or a provider SDK is not one.

## Code style

- `gofmt` clean, `go vet` clean, `make lint` before pushing.
- Packages have one job and a small exported surface; unexported by default until a caller exists.
- The interesting logic is a pure function over plain structs: no clock, no network, no database inside it. Time and HTTP are passed in.
- Errors are wrapped with context: `fmt.Errorf("sync series %s: %w", id, err)`. Export sentinel errors only where a caller branches on them (`ErrNotFound`).
- Logging is `log/slog` with structured fields. No `fmt.Println`, no log-and-return duplication.
- `context.Context` is the first parameter of anything that does I/O, and is honoured.
- User-facing strings live in translation tables with `ru` and `en`; code, comments, commits and docs are English.

## Testing

- `go test -race ./...` must pass with no network, no Docker files beyond the optional catcher, and no Jellyfin server.
- Table-driven tests for the tracker: one case per event kind and per real-world layout (absolute numbering, proper seasons, partially owned sequel, unknown episode count).
- HTTP clients tested against `httptest`: status codes, pagination, 401, 429 with `Retry-After`, malformed JSON.
- Store tests on a temporary database file, through the public API.
- A test that needs the real AniList or a real Jellyfin means the design is wrong.

## Git

- Identity, set per clone:

  ```sh
  git config user.name "Mimic890"
  git config user.email "144267059+Mimic890@users.noreply.github.com"
  ```

- Work lands **directly on `main`**. No feature branches, no pull requests, no force-push, no history rewriting.
- Conventional Commits, lowercase, imperative: `feat: add anilist retry`, `docs: document schedule`, `fix: count specials`.
- One logical change per commit; the message says *what changed and why*, not which files moved.

## Forbidden

- Mentioning AI, assistants, agents or prompts in commits, code, comments, docs, tags or release notes.
- Any write request to Jellyfin, or touching another service on the host.
- Committing secrets, tokens, database files or logs.
- Renaming or restructuring existing public behaviour without updating the docs in the same commit.
- Adding telemetry, analytics or a third outbound integration.

## Definition of done

- Tests written and passing, `make lint` clean.
- Docs updated if behaviour or configuration changed.
- The failure path considered: what happens on 401, 429, timeout, corrupt database, bad config.
- The change survives `docker build` and runs as the non-root user with `/state` writable.
