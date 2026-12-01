# Development

## Requirements

- Go 1.27.4 (the exact version in `go.mod`; newer patch releases are fine)
- Docker, for the image and for a local mail catcher

## Common tasks

```sh
make build      # static binary in bin/shirase
make test       # go test -race ./...
make cover      # coverage summary
make lint       # gofmt + go vet
make run        # build and one full cycle against config/config.yml
```

`go test ./...` must pass without Docker, without network access, and without a Jellyfin server. Everything that talks to the outside world is tested through `httptest`.

## Local run

1. Copy the example config:

   ```sh
   cp config/config.example.yml config/config.yml
   ```

2. Start a mail catcher instead of a real server:

   ```sh
   docker run -d --name mailpit -p 1025:1025 -p 8025:8025 axllent/mailpit
   ```

3. Point `mail` at `localhost:1025`, `tls: none`, and `jellyfin.url` at your server.
4. Run one cycle and open `http://localhost:8025` to read the result:

   ```sh
   make run
   ```

## Testing rules

- The tracker is a pure function over structs: table-driven tests, one case per event kind, plus the layouts that actually occur (absolute numbering, proper seasons, partially owned sequel, unknown episode count).
- Clients are tested against `httptest` servers: status codes, pagination, 401, 429 with `Retry-After`, malformed JSON.
- The digest is tested by rendering to a buffer and asserting on the produced HTML and plain text, not by sending mail.
- Store tests run against a temporary SQLite file; assertions go through the public store API, not raw SQL.
- No test may reach the real AniList or a real Jellyfin. If a test needs one, the design is wrong.

## Commit identity

```sh
git config user.name "Mimic890"
git config user.email "144267059+Mimic890@users.noreply.github.com"
```

Conventional Commits: `feat:`, `fix:`, `docs:`, `refactor:`, `test:`, `chore:`, `ci:`. Scope optional, lowercase, imperative, no trailing period.

## Branching and releases

- Work lands directly on `main`. No branches, no pull requests, no force-push.
- A release is a tag: `v0.1.0`, `v0.2.0`, and so on, following semver.
- Pushing a `v*` tag builds and pushes `ghcr.io/mimic890/shirase` with `X.Y.Z`, `X.Y` and `latest` tags for `linux/amd64` and `linux/arm64`.
- Breaking configuration changes get a minor bump and a note in the release description.

## CI

| job | runs on | does |
| --- | --- | --- |
| `test` | every push and PR | gofmt gate, `go vet`, `go test -race` |
| `image` | `v*` tags | multi-arch build and push to ghcr |

The gofmt job fails on any unformatted file, so run `make fmt` before pushing.

## Dependencies

- Add one only when it removes real work; the ceiling is four direct modules.
- Pin by updating `go.mod` and committing `go.sum` in the same commit.
- Dependabot handles routine bumps; major versions are applied by hand.
- Never add a provider SDK for something the standard protocol already covers.
