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

The ordered list of AniList media entries that make up one Jellyfin series. In anime, "season 2" is usually a different media object, not a `season` field - that is the single most important modelling decision in this project.

The chain is built from the id map (all entries sharing the library series' TMDB id, ordered by their season number), extended with `SEQUEL` relations for continuations the map does not know yet.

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

AniList has no lookup by TMDB or TVDB id, and libraries are usually titled in the
owner's language - so title search is unreliable by construction. Instead the
service uses a published id map as the bridge:

`anime-list-full.json` (the Fribb list, ~7 MB, community maintained) maps each
anime to its `anidb`, `mal`, `anilist`, `themoviedb`, `tvdb`, `imdb` and
`kitsu` ids, **plus the season number** it occupies in the TMDB and TVDB
numbering: `"season": {"tvdb": 3, "tmdb": 3}`.

Resolution order:

1. **Pinned.** An explicit user decision, stored forever, never re-evaluated.
2. **TMDB id.** Jellyfin's `ProviderIds.Tmdb` → every map entry with that
   `themoviedb.tv`. Entries are pre-filtered to serialised types
   (`TV`, `TV_SHORT`, `ONA`), so a compilation movie attached to the same id is
   not part of the chain.
3. **TVDB id.** Same lookup through `tvdb_id`, for libraries identified by TVDB.
4. **AniList id.** Used directly when Jellyfin already stores one.
5. **Search and score.** Last resort for titles absent from the map: title
   similarity, year within ±1, episode count within ±1. Below the threshold the
   title is stored as *ambiguous* and shown by `shirase match list`.

Steps 2-4 are exact, not heuristics: measured against a real 112-title library,
110 resolved through TMDB and 109 through TVDB, 45 of them expanding into a
multi-season chain. The fuzzy path exists for the handful of recent or obscure
titles the map has not picked up yet.

Never guess silently. A wrong match produces permanently wrong emails, which is
worse than a manual confirmation of five entries.

## Season alignment

The map states which season of the *library series* each AniList entry occupies.
That removes the hardest guessing in the whole project: entry order is
`season.tmdb`, not release date, and an entry without a season number falls back
to its AniList start date.

Several map entries can share one season - split cours list part 1 and part 2 as
separate AniList media in the same TMDB season. They are ordered by start date
and consumed sequentially, so the totals still line up with what is on disk.

Entries mapped to season 0 are the specials bucket and are dropped from the
chain. Jellyfin does not count specials as owned episodes, so keeping them would
consume part of the owned run and shift every later season by that amount.

Titles the map does not know yet, but AniList does - typically a sequel announced
this season - are added through `SEQUEL` relations from the last known entry.
This is the only place where relations are still needed.

Map lines that carry only a `mal_id` are resolved through AniList
`Media(idMal:)`. Three titles in the reference library needed exactly that: the
map knows their TMDB and MAL ids but has no AniList id for them.

## Sync

`shirase sync` reads the library and writes the resolved state. It sends nothing
and writes nothing to Jellyfin.

1. Refresh the id map when it is older than `mapping.refresh`. The stored ETag
   makes a refresh with no upstream change a single conditional request.
2. Read server info and the library list. Custom libraries (no collection type)
   are scanned unless `library_ids` names others.
3. Count real episodes per series: episodes in seasons above zero that exist on
   disk. Specials and virtual placeholders are excluded, because this number has
   to line up with what AniList says has aired.
4. Resolve each series in the order described above.
5. Write the title and its chain. Titles that left the library are removed - but
   only when no series failed to read, so one timeout cannot empty the database.

Measured on a 112-title library: 110 resolve through the map alone, 2 stay
ambiguous, a full scan takes about three seconds against a local Jellyfin.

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
