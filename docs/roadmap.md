# Roadmap

Ordered by dependency, not by appeal. Each milestone is usable on its own.

## M0 - design (done)

- Problem, scope, non-goals.
- Data flow, domain model, owned-episode algorithm, event kinds.
- Configuration reference, stack and structure.
- Rules for contributors and agents.

## M1 - skeleton (done)

- `go.mod` with the pinned toolchain and the dependency set (the mailer joins in M3).
- `internal/config`: parsing, defaults, validation, env overrides, secret resolution; tests first.
- `internal/store`: schema, migrations, title and event queries, delivery state.
- `shirase version`, `shirase sync` returning an empty result.

Exit criterion: `make test` green, binary builds statically, config errors readable.

## M2 - facts from both sources (done)

- `internal/jellyfin`: series pagination, per-library scans, owned episode counting.
- `internal/anilist`: GraphQL client, typed media, rate limiting, `Retry-After`.
- id map: download, cache and query `anime-list-full.json` by TMDB and TVDB id.
- `internal/match`: map resolution first, title scoring as fallback, ambiguous queue, `match list` and `match set`.
- Media cache in the store with TTL.

Exit criterion: against a real library, every title lands either matched or explicitly ambiguous - nothing silently wrong. Current reference point: 110 of 112 titles resolve through the map alone.

## M3 - the point of the project (done)

- `internal/tracker`: chain building, the sequential diff, all four event kinds.
- `internal/digest`: locales, HTML and text rendering, SMTP with the three TLS modes.
- `shirase check`, `shirase digest`, `shirase pending`.
- Scheduler and `run --once`.

Exit criterion: a fixture library produces the expected email in Mailpit, and a second run produces nothing.

## M4 - shaped for a server

- Dockerfile, compose snippet (done).
- Image published from CI on a tag.
- Graceful shutdown, structured logs (done), a health-check flag for the scheduler.
- `v0.1.0` after the first real week of use.

## M5 - matching quality

- Better anime title normalisation (romanisation variants, macrons, punctuation).
- Season-splitting heuristics for libraries that store one absolute run.
- A report command showing titles with no episodes, no match, or no AniList updates for years.

## Explicitly out of scope

Acquisition, conversion, renaming, artwork, playback, watch history, non-anime content. If a request needs any of those, it belongs in a different tool.
