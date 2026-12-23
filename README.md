<img src="internal/web/static/banner.png" width="100%" alt="cinatlas projector banner">

# cinatlas

Quick movie facts from the command line. Point it at a movie or a person and get
the one answer you wanted, without opening IMDB or asking a voice assistant.

It reads as "cinema atlas": a reference and a literal map. Filming locations resolve
to coordinates and link straight to Google Maps and Google Earth.

## What it answers

- Where a movie or series was filmed, on a map.
- Where the films shot in a place are set, and where the films set there were shot.
- Who is in a movie or series, and who directed or created it.
- Where a movie or series is streaming right now, and which services you already pay for.
- What else a person was in or directed.
- Who someone is and their notable roles.
- Which popular films fit your whole family at once: everyone's rating ceiling, the content
  each person cannot handle, the genres they would rather skip, and the actors they love.

## Deploy

The site runs on Fly as one always-on machine defined by `fly.toml`, behind Cloudflare. A push to
`main` runs the tests, deploys only when they pass, and then smoke tests the live machine.

The machine answers only requests that carry the origin secret, which Cloudflare adds to every
request it forwards, so direct hits on the host get a 403. `/healthz` always answers, for Fly's
health checks.

Fly secrets: `CINATLAS_TMDB_KEY`, `CINATLAS_DDTD_KEY`, and `CINATLAS_ORIGIN_SECRET`. GitHub
secrets: `FLY_API_TOKEN` (a deploy token for the app) and `CINATLAS_ORIGIN_SECRET` (the same
value, for the smoke test). In Cloudflare, a request header transform rule sets
`X-Cinatlas-Origin` to the secret on every request to the zone.

## Install

```
go install github.com/dcadolph/cinatlas@latest
```

Or build from a clone:

```
go build -o cinatlas .
```

## Configure

Data comes from TMDB, which needs a free key. Create one at themoviedb.org under
Settings, then API. A v3 key or a v4 read access token both work.

```
export CINATLAS_TMDB_KEY=your_key_here
```

For watch availability, set your country and the services you subscribe to once,
and every `watch` lookup uses them:

```
export CINATLAS_REGION=US
export CINATLAS_SERVICES="Netflix, Max, Amazon Prime"
```

## Use

```
cinatlas where "No Country for Old Men"
cinatlas at "Monument Valley"
cinatlas doubles Vancouver
cinatlas doubles --played-by "New York City"
cinatlas cast Heat
cinatlas watch Dune --services "Max, Prime"
cinatlas watch --tv "Breaking Bad"
cinatlas films "Denis Villeneuve"
cinatlas who "Stephen Tobolowsky"
cinatlas serve
```

Television series are first class. Add `--tv` to `where`, `cast`, or `watch` to
look up a series instead of a film, and the site gives each series its own page
at `/tv` with its run of years, seasons, network, creators, cast, filming
locations, and where it streams.

`at` searches the other direction: name a place, get the films with recorded
locations there. Coverage mirrors Wikidata, so film hubs are rich and small
towns can be empty.

`doubles` lists what Wikidata records: where the films shot at a place are set, when
that is somewhere else, with the distance between the two. `--played-by` flips the
question. A film set in one place and shot in another does not prove the one stood in
for the other, so the output says only where each film was set and shot.

`watch` reports where a title streams now, split into what a subscription
already covers and what costs extra to rent or buy. Set `--region` (default
`US`) for your country and `--services` to the ones you subscribe to, and the
output marks the services you already have. Availability comes from TMDB's
JustWatch-backed data and rotates as licensing windows change, so it is cached
for 6 hours instead of the usual 24.

The website calls a place a stand-in only when a title's article says so and a person has
read it there. `/doubles`
leads with those proven pairs and folds the rest below them, and title pages, globes,
and `where` show proven pairs alone.

A title page leads with the answer: one line naming where it was shot, then a map of the
places, grouped by the city or country that holds them.

`serve` runs the cinatlas website locally on 127.0.0.1:8878 and opens it in your
browser: one search box, poster and cast cards, filming locations on an embedded
map. Same data, same cache, zero setup beyond the key. On a movie page, the
where-to-watch heading has a country menu, and your pick and your services stay
in your browser. Once you name your services, poster cards everywhere show a
badge for films they already include.

The questions under the home page intro change at midnight Chicago time, the
same five for everyone that day, and no question's subject returns within two
weeks. Each one is drawn from the lists in `internal/web/prompts.toml`, which
`cinatlas prompts` fills from live data and which take hand edits freely. Every
night the site checks each subject's page, and a subject whose page has gone
thin sits out until it passes again.

`cinatlas standins --work <folder>` rebuilds the stand-ins the site ships with.
It lists every title filmed in one place and set in another, reads each title's
English Wikipedia article, and finds the pairs whose article says the one place
played the other while neither the plot nor the synopsis goes to the filming
place. Those are for a person to read. Only the pairs in `proven_standins` in
`internal/web/prompts.toml`, each read by hand, reach the site. A stopped run picks up from its work folder, and an
empty folder starts afresh. The first run reads several thousand articles at the
pace Wikipedia allows. It writes every matched sentence to `review.tsv` in the
folder, so a person can check them.

`/play` is the daily game: five films a day, the same for everyone, and a globe to
pin where the camera really was. `internal/game/films.json` holds the film pool,
each entry read by hand against its article, and `cinatlas game` deals the films
no day has used yet into new days. Days already dealt never change.

`/near` lists what was shot around you, or around a city you name. Your browser rounds
your location to a tenth of a degree before sending it, and the site never stores or
logs it.

Output is human-readable text by default. Add `--json` for machine output, and
`--pretty` to indent that JSON. Logs go to stderr, so data and diagnostics never mix.

## Caching

Successful responses are cached on disk for 24 hours, so repeat questions answer
instantly and stay clear of API rate limits. Streaming availability changes
faster than anything else, so it is fetched on its own and kept for 6 hours. The cache lives in the OS user cache
directory under `cinatlas`. Use `--refresh` to bypass it, `CINATLAS_CACHE_DIR` to
move it, and `CINATLAS_CACHE_TTL` (a Go duration like `1h` or `72h`) to change
freshness. A setting shorter than 6 hours applies to streaming data too.

## Where the locations come from

Locations merge from tiers, each labeled by source in the output: Wikidata
filming locations (structured), Wikipedia mining (street-level places linked
from the article's filming section), and production countries as the coarse
fallback. Films with zero pins link the IMDB locations page instead. Where the
story is *set* shows separately from where it *filmed*.

On the website every movie and every person gets a globe of their pins: the "Open the
globe" button, `/globe?id=<tmdb id>`, or `/globe?person=<tmdb id>`. It opens on the whole
Earth at night, turns to face the pins, and flies down to frame them, where the city
lights give way to streets. The world button pulls back out to the whole Earth.

## Data sources

TMDB supplies cast, crew, filmography, images, IMDB ids, and JustWatch-backed
streaming availability. Wikidata supplies filming locations, settings, and
coordinates. Wikipedia supplies street-level filming places. IMDB is a link
target only. NASA's Black Marble supplies the night Earth, and OpenFreeMap serves
OpenStreetMap streets, both with no key.

Link pictures draw on Natural Earth land outlines, which are public domain, and are set in
Bebas Neue and Space Grotesk, both under the SIL Open Font License kept beside them in
`internal/card/fonts`.

## Status

Live at cinatlas.com. The command line and the website share one data path, and every page is
built live from the sources above. See the design plan for what comes next.
