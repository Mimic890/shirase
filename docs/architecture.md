# Architecture

## Scope

`shirase` answers one question: *is there something new for a title I already own?* Everything else - acquisition, conversion, naming, artwork, playback - belongs to other tools and other people.

## Data flow

```
Jellyfin ──► jellyfin client ──► matcher ──► AniList client ──► media cache
                 │                  │                              │
                 │                  └──────────► chain builder ◄───┘
                 │                                     │
                 └── owned episodes ──────────► tracker (pure) ──► events
                                                                    │
                                                                  digest ──► SMTP
```

## Sources of truth

Ordering matters when things disagree:

1. **Jellyfin** owns *what you have*: series, episode counts, provider ids.
2. **AniList** owns *what exists and when it airs*: episodes, status, dates, sequels.
3. **SQLite** owns nothing authoritative. It caches responses, records matches, and keeps the event log with delivery state. Wiping it costs one re-sync, never data.

## Domain model

### Title

A series in Jellyfin, identified by its Jellyfin id. Holds the display name, year, owned episode count, and the resolved AniList media id with a match confidence.

### Chain

The ordered list of AniList media entries that make up one Jellyfin series, built by walking `SEQUEL` and `PREQUEL` relations. In anime, "season 2" is usually a different media object, not a `season` field - that is the single most important modelling decision in this project.

Each node carries: media id, title, status, episode count, aired count, start date, artwork, site url.

### Owned episodes

A single integer per title: how many real episodes exist on disk, excluding specials (season 0) and virtual placeholders.

### Event

A discovered change: `(title, kind, media id)` is unique, so the same information is never stored twice.

| kind | meaning |
| --- | --- |
| `episodes_aired` | own season, more episodes aired than owned |
| `sequel_announced` | continuation exists on AniList, not yet released |
| `sequel_premiere` | continuation started airing, none of it is owned |
| `sequel_aired` | continuation finished airing, none of it is owned |

An event row records: kind, title reference, AniList media id, a payload snapshot (name, counts, dates, artwork, links), detection time, and delivery time. `notified_at IS NULL` means pending.

## Core algorithm

Owned episodes are consumed **sequentially** along the chain:

```
owned = 24

[S1: 12 eps]        → covered 12, remaining 12
[S2: 12 eps]        → covered 12, remaining 0
[S3: announced]     → not released              → sequel_announced
```

This yields identical results whether Jellyfin stores proper seasons or one absolute run of 24 episodes in `Season 1`, which is why it is done this way instead of by matching season numbers.

Then, per node: `aired > owned` produces an episode finding. Position in the chain decides the kind - a gap on the first node is a normal episode gap, a gap on a later node with nothing owned is a sequel event.

The function takes `[]Node` and an `int`, returns `[]Finding`. No I/O, no clock, no database. Fully table-testable.

## Matching

Jellyfin series → AniList media, in order:

1. **Pinned.** An explicit user decision, stored forever, never re-evaluated.
2. **Provider id.** If Jellyfin already stores an AniList id.
3. **Search and score.** Title similarity (normalised: case, punctuation, romanisation folded), year within ±1, episode count within ±1, format. Above the configured threshold the match is accepted; below it the title is stored as *ambiguous* and shown by `shirase match list`.

Never guess silently. A wrong match produces permanently wrong emails, which is worse than a manual confirmation of five entries.

## Mail

- One message per digest period, `multipart/alternative` with HTML and plain text.
- Inline styles, single column, 600px, system fonts. No external CSS, no remote fonts, no tracking pixels - several clients strip them and they read as spam.
- Artwork is linked from AniList, not embedded, to keep the message small.
- Delivery is generic SMTP: implicit TLS (465), STARTTLS (587) or plain, configurable. No provider-specific code paths.
- A message is marked delivered only after a successful SMTP transaction; otherwise the events stay pending for the next run.

## Failure behaviour

| situation | behaviour |
| --- | --- |
| Jellyfin unreachable | abort before touching AniList; nothing is recorded |
| AniList 429 | honour `Retry-After`, back off, retry, keep responses cached |
| AniList media gone | mark the title gone, do not email |
| match ambiguous | skip the title, surface it in `match list` |
| SMTP failure | events stay pending, log the error, retry next digest |
| database corruption | safe to delete; rebuild by re-syncing |

## Non-goals

- Downloading, renaming, transcoding, organising, artwork management.
- Writing anything to Jellyfin.
- Being a general TV or movie tracker.
- Reading your watch history. Ownership is enough; "what you watched" is a different product.
