@AGENTS.md

# Notes for Claude

The full rules are in `AGENTS.md` (imported above). This file only repeats the parts that get violated most often.

## Before writing code

- Read `docs/architecture.md` and `docs/structure.md`.
- Check versions in `docs/stack.md` - never pin a version from memory.
- If a decision is not covered by the docs, ask instead of inventing a convention.

## Non-negotiables

- Jellyfin is **read-only**. No write, move, rename, delete.
- Jellyfin and AniList are the sources of truth; SQLite is a cache and an event log.
- Mail is **plain SMTP** with `implicit`, `starttls` or `none`. No provider SDK.
- Matching never guesses: below the threshold the title is ambiguous and reported.
- Secrets come from environment variables named in the config, never from the file.
- Events are stored before they are sent.

## Conventions

- Commit as `Mimic890 <144267059+Mimic890@users.noreply.github.com>`.
- Directly on `main`. No branches, no pull requests, no force-push.
- Conventional Commits, lowercase, imperative.
- Never mention AI, assistants or agents in commits, code, comments or docs.
- `go test -race ./...` and `make lint` must be clean before pushing.
