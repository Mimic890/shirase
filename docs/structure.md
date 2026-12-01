# Repository structure

```
.
├── README.md                     entry point: problem, behaviour, commands
├── AGENTS.md                     rules for anyone (human or agent) editing this repo
├── CLAUDE.md                     pointer to AGENTS.md
├── LICENSE
├── Dockerfile
├── Makefile
├── compose.yml
├── .github/
│   ├── workflows/ci.yml          test gate, image build on v* tags
│   └── dependabot.yml            weekly dependency updates
├── cmd/
│   └── shirase/
│       ├── main.go               flag parsing, command dispatch
│       ├── app.go                wiring, logging, commands
│       ├── sync.go               library scan, resolution, removal
│       ├── check.go              airing comparison, event creation
│       ├── send.go               digest rendering, delivery, marks
│       └── mapload.go            id map download and refresh
├── internal/
│   ├── config/                   YAML, defaults, validation, env secrets
│   ├── jellyfin/                 read-only Jellyfin client
│   ├── anilist/                  GraphQL client, types, rate limiting
│   ├── titlemap/                 the published id map: fetch, parse, index
│   ├── match/                    Jellyfin series → AniList chain
│   ├── tracker/                  chain building and the pure diff
│   ├── store/                    SQLite schema, queries, event log
│   └── digest/                   templates, rendering, SMTP delivery
├── config/
│   └── config.example.yml        annotated configuration
└── docs/
    ├── architecture.md
    ├── configuration.md
    ├── development.md
    ├── roadmap.md
    ├── stack.md
    └── structure.md
```

## Package responsibilities

| package | owns | must not |
| --- | --- | --- |
| `internal/config` | parsing, defaults, validation, secret resolution | know about HTTP or SQL |
| `internal/jellyfin` | the Jellyfin API contract | write anything, or route decisions |
| `internal/anilist` | the GraphQL contract, rate limits, retries | cache responses (the store does that) |
| `internal/titlemap` | fetching, parsing and indexing the id map | decide what a match means |
| `internal/match` | resolution order, chain building, confidence | perform I/O except the explicit fallback lookups |
| `internal/tracker` | chain building and the diff | perform I/O of any kind |
| `internal/store` | schema, queries, migrations, event state | contain business rules |
| `internal/digest` | templates, locales, SMTP | decide what counts as news |
| `cmd/shirase` | flags, scheduling, wiring | hold logic worth testing |

## Rules for new code

- Pure logic goes in the package that names the concept, not in `cmd`.
- If a function needs the clock or the network to be tested, pass it in as a parameter or an interface.
- A new external integration gets its own package with the same shape: client, typed response, one error style.
- Templates and translations are embedded with `go:embed`; the binary stays self-contained.
- New directories are added here before they are added to the tree.
