-- playlog database schema (version 2).
-- All timestamps are UTC, ISO-8601 with milliseconds: 2026-11-27T15:32:10.123Z

-- One row per artist seen in any play.
CREATE TABLE IF NOT EXISTS artists (
  artist_id   TEXT PRIMARY KEY,  -- Spotify artist ID, or "local:<name>" for local files
  name        TEXT NOT NULL,
  spotify_url TEXT               -- https://open.spotify.com/artist/...
);

-- One row per album (also singles, EPs and compilations).
CREATE TABLE IF NOT EXISTS albums (
  album_id               TEXT PRIMARY KEY,  -- Spotify album ID, or "local:<name>"
  name                   TEXT NOT NULL,
  artist_names           TEXT NOT NULL,     -- credited artists joined with ", " (see album_artists for IDs)
  album_type             TEXT,              -- album | single | compilation
  release_date           TEXT,              -- 2018-10-12, 2018-10 or 2018 (see precision)
  release_date_precision TEXT,              -- day | month | year
  total_tracks           INTEGER,
  image_url              TEXT,              -- largest cover image (usually 640x640)
  spotify_url            TEXT
);

-- Album credits, in the order Spotify lists them (position 0 = main artist).
CREATE TABLE IF NOT EXISTS album_artists (
  album_id  TEXT NOT NULL REFERENCES albums(album_id),
  artist_id TEXT NOT NULL REFERENCES artists(artist_id),
  position  INTEGER NOT NULL,
  PRIMARY KEY (album_id, artist_id)
);

-- One row per track.
CREATE TABLE IF NOT EXISTS tracks (
  track_id     TEXT PRIMARY KEY,  -- Spotify track ID, or the spotify:local:... URI for local files
  name         TEXT NOT NULL,
  artist_names TEXT NOT NULL,     -- credited artists joined with ", " (see track_artists for IDs)
  album_id     TEXT NOT NULL REFERENCES albums(album_id),
  duration_ms  INTEGER,           -- full length of the track, not how long it was listened to
  explicit     INTEGER,           -- 1 = explicit, 0 = not
  disc_number  INTEGER,
  track_number INTEGER,
  isrc         TEXT,              -- International Standard Recording Code
  is_local     INTEGER NOT NULL DEFAULT 0,
  spotify_url  TEXT
);

-- Track credits, in order (position 0 = main artist).
CREATE TABLE IF NOT EXISTS track_artists (
  track_id  TEXT NOT NULL REFERENCES tracks(track_id),
  artist_id TEXT NOT NULL REFERENCES artists(artist_id),
  position  INTEGER NOT NULL,
  PRIMARY KEY (track_id, artist_id)
);

-- One row per play. This is the main table.
CREATE TABLE IF NOT EXISTS plays (
  played_at    TEXT PRIMARY KEY,  -- when the play ended (as Spotify reports it), UTC
  track_id     TEXT NOT NULL REFERENCES tracks(track_id),
  context_type TEXT,              -- what it was played from: album | playlist | artist | collection | NULL
  context_uri  TEXT,              -- e.g. spotify:album:..., spotify:playlist:...
  logged_at    TEXT NOT NULL      -- when playlog saved it
);
CREATE INDEX IF NOT EXISTS plays_track_id ON plays(track_id);

-- One row per sync, for "playlog status" and spotting gaps.
CREATE TABLE IF NOT EXISTS sync_runs (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  started_at   TEXT NOT NULL,
  finished_at  TEXT NOT NULL,
  fetched      INTEGER NOT NULL DEFAULT 0,  -- items returned by Spotify (max 50)
  new_plays    INTEGER NOT NULL DEFAULT 0,  -- of those, how many were not already saved
  possible_gap INTEGER NOT NULL DEFAULT 0,  -- 1 = all fetched plays were new, so older ones may be missing
  error        TEXT                         -- NULL when the sync succeeded
);

-- Everything about each play in one flat row. Start here for most questions.
CREATE VIEW IF NOT EXISTS plays_full AS
SELECT
  p.played_at,
  t.name AS track,
  t.artist_names AS artists,
  al.name AS album,
  al.artist_names AS album_artists,
  al.album_type,
  al.release_date,
  t.duration_ms,
  t.explicit,
  p.context_type,
  p.context_uri,
  t.track_id,
  al.album_id,
  al.image_url
FROM plays p
JOIN tracks t  ON t.track_id = p.track_id
JOIN albums al ON al.album_id = t.album_id;

-- Things to leave out of "my" listening, e.g. music other people play on this account.
-- Plays are never deleted: the my_plays view below just hides matching ones.
CREATE TABLE IF NOT EXISTS ignored (
  kind     TEXT NOT NULL CHECK (kind IN ('artist', 'track', 'album', 'playlist')),
  id       TEXT NOT NULL,  -- bare Spotify ID of the artist/track/album/playlist (no spotify:... prefix)
  name     TEXT,           -- for humans; may be NULL for playlists
  added_at TEXT NOT NULL,
  PRIMARY KEY (kind, id)
);

-- plays_full without ignored plays. Use this for questions about the user's own listening.
-- A play is hidden if its track or album is ignored, if any credited track or album artist
-- is ignored, or if it was played from an ignored playlist.
-- Recreated on every start so databases from older versions get the current definition.
-- Each NOT IN list is computed once per query (not once per play), so this stays fast
-- with a long history.
DROP VIEW IF EXISTS my_plays;
CREATE VIEW my_plays AS
SELECT f.*
FROM plays_full f
WHERE f.track_id NOT IN (SELECT id FROM ignored WHERE kind = 'track')
  AND f.album_id NOT IN (SELECT id FROM ignored WHERE kind = 'album')
  AND coalesce(f.context_uri, '') NOT IN (SELECT 'spotify:playlist:' || id FROM ignored WHERE kind = 'playlist')
  AND f.track_id NOT IN (SELECT track_id FROM track_artists
                         WHERE artist_id IN (SELECT id FROM ignored WHERE kind = 'artist'))
  AND f.album_id NOT IN (SELECT album_id FROM album_artists
                         WHERE artist_id IN (SELECT id FROM ignored WHERE kind = 'artist'));
