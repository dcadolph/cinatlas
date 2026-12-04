# cinatlas Design

## Overview

cinatlas answers the quick questions people actually ask while watching something,
without opening IMDB, asking a voice assistant, or running a web search. It is a
small, fast reference and map for film. Point it at a movie or a person and it
returns the one fact you wanted.

The name reads as "cinema atlas": a reference compendium and a literal map. The map
half is real. Filming locations resolve to coordinates, link straight to Google Maps
and Google Earth, and render on an interactive globe.

## Core questions

1. What else was this person in? (person to filmography)
2. Who is that, and where do I know them from? (name to person and notable roles)
3. Where was this filmed? (title to real-world locations on a map)
4. Where can I watch this right now? (title to the services carrying it in your
   region, split into what a subscription already covers and what costs extra)

Plus the natural adjacent: what else did this director make, who directed this, and
what is worth watching next.

Every title question works for television series as well as films. A series is the
same shared title type with a block of series facts (seasons, episodes, networks,
creators, status, and end year), so the card, the streaming panel, the badges, and
the globe serve both without a second code path. TMDB's series endpoints have the
same watch/providers shape, and the IMDB id from their external ids drives the
same Wikidata location lookup.

## Non-goals

- Not a tracker, watchlist, or social feed. Those exist and are crowded.
- Not a review aggregator. It reports facts and links out for the rest.
- No accounts, ads, or paid tiers.

## Data sources

| Source | Role | Notes |
|---|---|---|
| TMDB | Cast, crew, filmography, posters, backdrops, trending, IMDB ids | Free key required |
| TMDB watch/providers | Streaming availability by region and access kind, watch-page link | JustWatch-backed, its own call, cached 6 hours |
| Wikidata | Filming locations (P915), settings (P840), countries (P495), coordinates (P625), Wikipedia sitelink | One SPARQL query per film |
| Wikipedia | Street-level filming places mined from the article's filming section | Links with coordinates only |
| IMDB | Outbound deep links: title, name, locations, full credits | No API used |

## Location pipeline

Locations are the moat, so they merge from tiers in `internal/locate`:

1. Wikidata P915 filming locations, the structured base.
2. Wikipedia mining: find the film's article via the Wikidata sitelink, find its
   filming or production section, collect the place articles linked there, resolve
   their coordinates in one batch call. A mined place with the same name upgrades an
   unresolved base entry; new places append. Links without coordinates drop, which
   filters people and films out naturally.
3. Production countries as the coarse fallback when nothing else exists.

Every location carries its source, shown in the UI. Zero-pin films link the IMDB
locations page instead of dead-ending. Settings (P840) display separately as
"Set in", never mixed with where the film shot.

## Availability

Availability answers "where can I watch this, truly, right now." TMDB's
watch/providers data is JustWatch-backed and fetched in its own call beside the
movie details, so it can expire sooner. The response is keyed by country and
carries every country at once, so switching countries costs no extra request
upstream. The client keeps a default region, US, for the CLI and the first page
render.

On the web the viewer picks a country from a menu in the where-to-watch heading.
Pages are cached at the edge, which ignores cookies, so the country never rides
on the page request. The page renders the default country, and the browser then
fetches just the panel for the viewer's country from `/watch/panel`, a URL keyed
by movie and country that is safe to cache. Until the viewer picks, the country
is guessed from the browser's language, such as GB from en-GB. The pick lives in
localStorage beside the services list, and family fit sends it along so its
"on your services" check uses the same country.

Each service appears once. A provider that both rents and sells a title is one
entry with both kinds merged and ordered best first, not two rows that read as
duplicates. Services group by access kind, best-for-the-viewer first: stream
(included in a subscription), free, ads, rent, buy. The split between included
and pay-extra is the point. A web search tells you a title is "on"
a service; it rarely tells you whether your subscription already covers it.

Personalization stays local. The viewer names the services they subscribe to
and each matching provider is tagged as already theirs. A service matches
a provider name when it starts at a word, ignoring case and reading "+" as
"plus", so "prime" matches "Amazon Prime Video" and "disney+" matches "Disney
Plus", but "max" does not match "Cinemax". The Go code and the browser apply
the same rule. On the CLI the list comes from a flag or environment variable; on
the web it lives in browser localStorage and never leaves the device. Nothing
about a viewer's subscriptions is stored server-side or sent anywhere.

Once a viewer has named services, poster cards across the site carry a small
badge for films their services already include. The browser asks
`/watch/badges` about the cards as they near the screen, up to 24 ids per
request, sending only ids and a country. The server answers with each film's
included services from the same 6-hour availability cache, and the browser does
the matching, one name per service the viewer named. A viewer with no services
set makes no requests at all.

Availability rotates as licensing windows open and close, so it is the most
perishable data cinatlas holds. It is fetched apart from the movie details and
cached for 6 hours, against 24 for everything else, and a failed fetch says the
answer is unknown rather than "not streaming". The region is always shown so a
stale or wrong-country answer is never silent.

## Architecture

The CLI is a thin shell over small packages a web server reuses without change.

- `cmd/` holds command dispatch and flag handling.
- `internal/tmdb` is the TMDB client: search, details, filmography, trending,
  now-playing, upcoming, recommendations.
- `internal/wikidata` resolves place facts and the Wikipedia article in one query.
- `internal/wikipedia` mines the filming section for coordinate-bearing places.
- `internal/locate` merges the tiers into one answer for both CLI and web.
- `internal/imdb` builds outbound links. Pure functions, no network.
- `internal/httpcache` is a caching HTTP transport shared by every client.
  Successful GET responses land on disk and answer repeat questions without the
  network. Cache keys strip the API key.
- `internal/web` is the site: templates and static assets embedded, handlers over
  the same packages, plus the interactive globe. Pages link each static file with
  a hash of its content in the URL, so a deploy that changes a file changes its
  URL, and browsers and the edge can keep each version for a year.
- `internal/model` holds the shared types; `internal/render` the human CLI output;
  `internal/jsonutil` and `internal/logutil` centralize output and logging.

Logging goes to stderr. Data goes to stdout, human-readable by default and JSON
under `--json`. Standard library only; the web map uses MapLibre GL from a CDN in
the browser, not a Go dependency.

## Command surface

| Command | Answers |
|---|---|
| `cinatlas where <title>` | Where it filmed and where it is set |
| `cinatlas at <place>` | Which films shot at a place, reverse lookup |
| `cinatlas cast <title>` | Who is in it and who directed |
| `cinatlas watch <title>` | Where it streams now, split into included and pay-extra |
| `cinatlas films <person>` | What else they made |
| `cinatlas who <name>` | Who that is and their notable roles |
| `cinatlas serve` | The website, locally |
| `cinatlas version` | Build version |

Global flags: `--json`, `--pretty`, `--refresh` to bypass the cache,
`--region` for watch availability, `--services` to tag what you already have,
`--tv` to make `where`, `cast`, and `watch` look up a series, `--log-level`.

## Website

`cinatlas serve` on 127.0.0.1:8878. Cinema-styled: Bebas Neue poster titles,
Playfair italic taglines, marquee gold on deep black, film grain, marquee light
strip, dark and light modes. Home is three poster walls: trending, in theaters,
coming soon. Movie pages: backdrop hero, chips, top-billed cast shelf, locations
with source badges and an OpenStreetMap embed, a full-page globe with every pin,
set-in chips, more-like-this row. The globe opens on the whole Earth under NASA's
Black Marble night imagery, turns to face the pins, and flies down to frame them,
where the lights fade into OpenFreeMap's dark street map. Pins that span the date
line frame across it. Reduced-motion settings skip the flight. A where-to-watch block leads the
body: a country menu in its heading, provider chips grouped into included and
pay-extra, a "your services" box that greens the ones you already have, and a
link to all watch options.
Person pages: portrait hero and a poster-shelf filmography with merged roles,
filterable by role (as actor versus as director or crew), medium (film or
television), and genre, and sortable by fame, rating, year, or title. The
role filter separates a person's acting from their directing and producing,
which otherwise mix in one list. Film and series credits both link to their
pages. Series pages at `/tv` reuse the movie card with the run of years,
season and episode counts, networks, and creators, and search shows series in
their own shelf.

An after-dark lens lives behind the devil in the top bar, gated by an 18+
confirmation stored locally. Selection is keyword-driven: films qualify by the
sexual-theme tags the community gave them, never by rating alone, so an R
earned by violence cannot enter. Anchor tags qualify a film on their own;
booster tags only sharpen the heat ranking, which keeps chaste dramas about
adjacent themes off the general shelf. Curated shelves cover erotic thrillers,
grindhouse sleaze, the NC-17 canon, affairs, and queer desire, and every
person page carries its own devil that runs the same lens over just their
billed films. Each card links
the IMDB parents guide and site-scoped searches on the nudity databases and
the cut-comparison archive, marked explicit where they are. Everything is
mainstream cinema: TMDB's adult catalog stays excluded, the page is noindexed,
and pornography is permanently out of scope for the site.

Family fit finds popular films that pass every member of a household at once:
each person's rating ceiling and the content topics they cannot handle exclude a
film, the genres they would rather skip rank it lower, and their favorite actors
rank it higher. Skips always outrank favorites, so no one is outvoted into a film
they flagged. Profiles live in the browser and travel as share links.

A menu in the top bar links search, the source, the design doc, and the
upstream data sites: TMDB, IMDB, Wikidata, and JustWatch.

## Configuration

| Setting | Environment variable | Required |
|---|---|---|
| TMDB API key | `CINATLAS_TMDB_KEY` | Yes |
| Output mode | `CINATLAS_JSON` | No |
| Output format | `CINATLAS_PRETTY` | No |
| Watch region | `CINATLAS_REGION` | No |
| Your services | `CINATLAS_SERVICES` | No |
| Log level | `CINATLAS_LOG_LEVEL` | No |
| Cache directory | `CINATLAS_CACHE_DIR` | No |
| Cache freshness | `CINATLAS_CACHE_TTL` | No |
| Cache size cap in MB | `CINATLAS_CACHE_MAX_MB` | No |

## Roadmap

Done: CLI, disk cache, website with discovery walls, tiered location pipeline,
globe, watch availability with local personalization, family fit with favorite
actors, public hosting at cinatlas.com.

Next: favorite directors and genres in family fit, which reuse the same boost.

## Open questions

- Face and voice lookup for "who is that" is out of reach without an image
  pipeline. Name and title lookup stand in.
- Whether the full flag, environment, file, and default config layer is worth
  building before the data path is proven end to end.
