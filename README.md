# playlog

playlog keeps a local log of everything you play on Spotify, in a SQLite file you own.

Spotify's API only remembers your **last 50 plays**. playlog checks them every few minutes and
saves each new play, so over time you build a complete listening history: every song, with
the exact time you played it. It's a single binary with nothing else to install, made to
run all the time on a small server.

- **Private:** your data stays in a file on your machine. playlog only talks to Spotify.
- **No open ports:** login works by pasting a URL back into the terminal.
- **Read-only:** playlog asks Spotify only for permission to read what you played.
- **Your whole history:** import Spotify's data export to fill in everything from before you
  started, back to the day you opened your account.
- **Skip other people's music:** ignore artists or playlists that family members play on your
  account, without deleting anything.
- **Ready for questions:** the [data reference](#the-data) below explains every table, so you
  (or an LLM) can query it directly.

## Contents

- [Install](#install)
- [Create a Spotify app](#create-a-spotify-app-once)
- [Log in](#log-in-once)
- [Keep it running](#keep-it-running)
- [Check it's working](#check-its-working)
- [Import your full history](#import-your-full-history)
- [The data](#the-data)
- [Limits](#limits)
- [Build from source](#build-from-source)

## Install

Download the binary for your system from the
[latest release](https://github.com/gravityblast/playlog/releases/latest). On a Linux x86-64 server:

```sh
curl -sSL https://github.com/gravityblast/playlog/releases/latest/download/playlog_linux_amd64.tar.gz | tar xz playlog
sudo mv playlog /usr/local/bin/
playlog version
```

Other builds: `playlog_linux_arm64`, `playlog_darwin_arm64` (Apple Silicon), `playlog_darwin_amd64`,
`playlog_windows_amd64` (`.zip`).

Or with Go installed: `go install github.com/gravityblast/playlog@latest`.

## Create a Spotify app (once)

playlog uses your own Spotify app, so nobody else's keys are involved.

1. Go to the [Spotify developer dashboard](https://developer.spotify.com/dashboard) and log in.
2. Click **Create app**. Name and description can be anything.
3. Add this **Redirect URI**: `http://127.0.0.1:8080/callback`
   (any `http://127.0.0.1:<port>/<path>` works; pass it with `--redirect-uri` if you use another).
4. Tick **Web API** and save.
5. Copy the **Client ID**. You don't need the client secret: playlog uses PKCE.

## Log in (once)

Run this on the machine where playlog will run, even over SSH:

```sh
SPOTIFY_CLIENT_ID=your_client_id playlog login
```

Your Spotify app must have the redirect URI playlog uses (`http://127.0.0.1:8080/callback` unless
you pass `--redirect-uri` or set `$PLAYLOG_REDIRECT_URI`). playlog prints which one it's using; if
Spotify says *"INVALID_CLIENT: Invalid redirect URI"*, the two don't match.

playlog prints a link. Open it in a browser on any device and approve. The browser then tries to
open `http://127.0.0.1:8080/callback?code=...` and shows an error page, which is expected: nothing
listens there. Copy the full address from the browser bar, paste it into the terminal and press
Enter. playlog checks it, gets a token and saves it. You won't need to log in again unless you
revoke access.

## Keep it running

**With systemd (recommended on a server).** From a clone of this repo, after `playlog login`:

```sh
make install    # build and copy the binary to /usr/local/bin
make service    # install and start the systemd service, as your user
make logs       # watch it work (Ctrl+C stops watching, not playlog)
```

Run `make` as your normal user, not `sudo make`: it calls sudo itself where needed. Later,
`make update` pulls, rebuilds and restarts; `make status` shows whether it's running;
`make uninstall-service` removes the service and keeps your data.

To do it by hand instead: copy [`contrib/playlog.service`](contrib/playlog.service) to
`/etc/systemd/system/`, replace `YOUR_USER` with your username and `/home/YOUR_USER` with your
home directory, then run `sudo systemctl daemon-reload && sudo systemctl enable --now playlog`.
`journalctl -u playlog -f` follows the logs (`-u` means unit, systemd's word for a service).

`playlog run` syncs immediately, then every 15 minutes (`--interval` changes it).

**With cron.** `playlog sync` fetches once and exits:

```cron
*/15 * * * * /usr/local/bin/playlog sync --quiet
```

**How often?** Spotify only returns your last 50 plays. Listening non-stop to 3–5 minute songs, 50
plays take about 2.5–4 hours, so syncing every 15–30 minutes never misses anything, and the
occasional skipped sync is harmless. If a sync ever finds 50 plays that are all new, playlog warns
that some plays may be missing.

## Check it's working

```sh
playlog status
```

```
Data directory: /home/you/.playlog
Database:       /home/you/.playlog/playlog.db
Spotify:        logged in

Plays:          1284 (612 tracks, 143 albums, 98 artists)
First play:     2026-11-27 16:00 CET
Latest play:    2026-12-14 21:47 CET

Syncs:          1630
Last sync:      2026-12-14 22:00 CET (ok, 2 new)
Last success:   2026-12-14 22:00 CET

Recent plays:
  2026-12-14 21:47 CET  Aozora — Karnivool
  ...
```

## Commands

| Command | What it does |
|---|---|
| `playlog login` | Connect your Spotify account (`--client-id`, `--redirect-uri`) |
| `playlog sync` | Fetch new plays once and exit (`--quiet`) |
| `playlog run` | Sync now and every `--interval` (default `15m`) until stopped |
| `playlog status` | Login state, totals, last sync, recent plays |
| `playlog ignore <kind> <what>` | Leave an artist, track, album or playlist out of `my_plays` (`--name`) |
| `playlog ignored` | List ignore rules and how many plays each hides |
| `playlog unignore <kind> <what>` | Remove an ignore rule |
| `playlog import <zip or folder>` | Load your full history from a Spotify data export (`--dry-run`, `--min-seconds`) |
| `playlog guide` | Print this README with your database path at the top (hand it to an LLM) |
| `playlog schema` | Print the database schema with comments |
| `playlog version` | Print the version |

Run `playlog` with no arguments to see the commands and where your files are.

### Leaving out other people's listening

If family or friends play music on your account, ignore it instead of deleting it:

```sh
playlog ignore artist "Peppa Pig"
playlog ignore album "Frozen (Original Motion Picture Soundtrack)"
playlog ignore playlist https://open.spotify.com/playlist/37i9dQZF1DX... --name "Kids car"
playlog ignored
playlog unignore artist "Peppa Pig"
```

Artists, tracks and albums can be given by name, if they're already in your log, or by Spotify link,
URI or ID. Playlists need a link (Share → Copy link to playlist). An ignored artist hides every play
where they're credited, including features.

Ignored plays stay in the database; they're only left out of the [`my_plays`](#tables) view. Use
`my_plays` for questions about your own listening. Songs played from search, radio or autoplay
have no playlist, so a playlist rule can't catch them; ignore the artist instead.

### Import your full history

The live sync can only start from today. For everything before, ask Spotify for your data:
**Spotify account → Privacy settings → Download your data → Extended streaming history**. It
takes a few days to arrive as a zip. Then:

```sh
playlog import --dry-run ~/Downloads/my_spotify_data.zip   # see what it would do
playlog import ~/Downloads/my_spotify_data.zip
```

You can pass the zip or the folder it unzips to. The import:

- keeps only **songs played for 30 seconds or more**, the same plays the live sync sees, so the
  whole history means the same thing (change it with `--min-seconds`). Podcasts are left out.
- looks up each new track's album, artists and IDs on Spotify (50 per request; you need to be
  logged in). A track Spotify no longer has is saved with the export's names, and its album and
  artist get IDs starting with `export:`.
- skips plays already in the database, including ones the live sync saved (same track within
  90 seconds), so it's safe to run again with a newer export.
- leaves `context_type`/`context_uri` empty: the export doesn't say what you played a song from.

Imported plays use the export's time, to the second (`…:52.000Z`). Ignore rules apply to them
like to any other play. If playlog runs on a server, either run the import there or stop the
service, copy the database to your computer, import, and copy it back, so no plays are lost
in between.

### Where files are kept

Everything lives in **`~/.playlog`**. To use another directory, pass `--data-dir` to any command
or set `$PLAYLOG_DATA_DIR`. If you have `$XDG_DATA_HOME` set, playlog uses `$XDG_DATA_HOME/playlog`.

The directory holds two files, both readable only by you:

- `playlog.db`: the SQLite database
- `token.json`: your Spotify access and refresh tokens. Keep it private; it lets anyone read your
  listening history. It never contains a client secret.

## The data

This section is written so you can hand it to an LLM and ask questions like *"what were my top 10
albums in December?"*. `playlog guide` prints this whole README with the path to your database at the
top, so an LLM with shell access only needs: *"Run `playlog guide`, then answer: …"*.

### Overview

- **One row in `plays` = one time you played a track.** Playing a song three times gives three rows.
- **Start with the `my_plays` view** for questions about the user's own listening. It's one flat
  row per play, without music the user chose to ignore (for example, songs family members play on
  the account). `plays_full` has the same columns and includes everything.
- **Timestamps are UTC text**, ISO-8601 with milliseconds: `2026-11-27T15:32:10.123Z`. Text order
  is time order, so `played_at >= '2026-12-01'` works. For local time, convert first, e.g.
  `datetime(played_at, '+1 hours')` for CET (`+2 hours` in summer), or `datetime(played_at, 'localtime')`
  if the machine's time zone is yours.
- `played_at` is when Spotify recorded the play, which is about when the track **finished or was
  stopped**.
- Plays can come from the live sync or from an [imported export](#import-your-full-history). Both
  only contain plays of 30+ seconds. Imported ones have no `context_type` and their times end in
  `.000Z`.

### Tables

**`my_plays`** (view): one row per play, leaving out anything in the `ignored` table. **Use this by
default.**

**`plays_full`** (view): same columns as `my_plays`, but includes every play.

| Column | Meaning | Example |
|---|---|---|
| `played_at` | When the play was recorded, UTC | `2026-11-27T15:32:10.123Z` |
| `track` | Track name | `Aozora` |
| `artists` | Track artists, comma-separated, main artist first | `Polyphia, Jason Richardson` |
| `album` | Album name | `In Verses` |
| `album_artists` | Album artists, comma-separated | `Karnivool` |
| `album_type` | `album`, `single` or `compilation` (EPs are `single`) | `album` |
| `release_date` | Album release date (`YYYY-MM-DD`, `YYYY-MM` or `YYYY`) | `2026-02-06` |
| `duration_ms` | Full track length in ms, **not** how long you listened | `301000` |
| `explicit` | `1` if explicit | `0` |
| `context_type` | What you played it from: `album`, `playlist`, `artist`, `collection` (Liked Songs) or NULL | `album` |
| `context_uri` | Spotify URI of that album/playlist/artist | `spotify:album:2QJh...` |
| `track_id` | Spotify track ID | `4uLU6hMCjMI75M1A2tKUQC` |
| `album_id` | Spotify album ID | `2QJhJYgrwIL5C8x7FphmVk` |
| `image_url` | Album cover, largest size (usually 640×640) | `https://i.scdn.co/image/...` |

**`plays`**: `played_at` (primary key), `track_id`, `context_type`, `context_uri`, `logged_at`
(when playlog saved it).

**`tracks`**: `track_id`, `name`, `artist_names`, `album_id`, `duration_ms`, `explicit`,
`disc_number`, `track_number`, `isrc` (standard recording code, the same recording across
releases), `is_local` (`1` for local files), `spotify_url`.

**`albums`**: `album_id`, `name`, `artist_names`, `album_type`, `release_date`,
`release_date_precision` (`day`/`month`/`year`), `total_tracks`, `image_url`, `spotify_url`.

**`artists`**: `artist_id`, `name`, `spotify_url`.

**`track_artists`** / **`album_artists`**: link tables with `position` (0 = main artist). Use them
to count by artist correctly when a track has several artists.

**`ignored`**: what to leave out of `my_plays`. Columns: `kind` (`artist`, `track`, `album` or
`playlist`), `id` (the bare Spotify ID, e.g. `37i9dQZF1DXcBWIGoYBM5M`, without the `spotify:...`
prefix), `name` (a label, may be NULL), `added_at`. A play is left out if its track or album is
listed, if any of its track or album artists is listed, or if it was played from a listed playlist
(`context_uri = 'spotify:playlist:' || id`). When the user says "ignore X", either run
`playlog ignore <kind> <name-or-link>` or insert a row:

```sql
INSERT INTO ignored (kind, id, name, added_at)
SELECT 'artist', artist_id, name, strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
FROM artists WHERE name = 'Peppa Pig' COLLATE NOCASE;
```

**`sync_runs`**: one row per sync: `started_at`, `finished_at`, `fetched` (max 50), `new_plays`,
`possible_gap` (`1` = some plays may be missing before this sync), `error` (NULL if it worked).

IDs are Spotify IDs, except local files: their track ID is the `spotify:local:...` URI and their
album and artist IDs are `local:<name>`. `playlog schema` prints the full SQL with comments.

### Example queries

Open the database with `sqlite3 ~/.playlog/playlog.db`.

Top albums of a month:

```sql
SELECT album, album_artists, count(*) AS plays
FROM my_plays
WHERE played_at >= '2026-12-01' AND played_at < '2027-01-01'
GROUP BY album_id
ORDER BY plays DESC
LIMIT 10;
```

Top artists this year, counting every credited artist:

```sql
SELECT ar.name, count(*) AS plays
FROM my_plays p
JOIN track_artists ta ON ta.track_id = p.track_id
JOIN artists ar ON ar.artist_id = ta.artist_id
WHERE p.played_at >= '2026-01-01'
GROUP BY ar.artist_id
ORDER BY plays DESC
LIMIT 20;
```

Estimated listening hours per month (assumes full plays; see [Limits](#limits)):

```sql
SELECT substr(played_at, 1, 7) AS month, round(sum(duration_ms) / 3600000.0, 1) AS hours
FROM my_plays
GROUP BY month
ORDER BY month;
```

Plays per day, in local time (CET):

```sql
SELECT date(played_at, '+1 hours') AS day, count(*) AS plays
FROM my_plays
GROUP BY day
ORDER BY day DESC
LIMIT 30;
```

Every play of one song:

```sql
SELECT played_at, context_type
FROM my_plays
WHERE track LIKE '%Aozora%'
ORDER BY played_at;
```

First time you played each album:

```sql
SELECT album, album_artists, min(played_at) AS first_played
FROM my_plays
GROUP BY album_id
ORDER BY first_played DESC;
```

## Limits

These come from Spotify's API, not from playlog:

- **No listening time or skips.** Each play counts as one, whether you listened to all of it or not.
  `duration_ms` is the track's length.
- **Very short plays are missing.** Plays under about 30 seconds usually don't appear.
- **No podcasts.** Only music tracks are returned.
- **No device, shuffle or location information.**
- **Only from when you start.** The API can't fetch older history; use
  [`playlog import`](#import-your-full-history) with Spotify's data export for that.
- **Private sessions** aren't recorded by Spotify, so playlog doesn't see them.

## Build from source

```sh
git clone https://github.com/gravityblast/playlog
cd playlog
go test ./...
go build -o playlog .
```

No C compiler is needed: playlog uses a pure-Go SQLite driver. Releases are built by GoReleaser
when a `v*` tag is pushed.

## License

MIT
