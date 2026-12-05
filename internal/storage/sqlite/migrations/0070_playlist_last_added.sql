-- When entries were last added to a playlist (issue #125).
--
-- A playlist is the one folder whose DateLastMediaAdded is not a constant: the
-- reference reports the instant its contents last grew, so adding an entry
-- moves it while removing one, reordering and renaming do not. Nothing in the
-- item row can answer that (date_created is when the playlist appeared, and
-- the entries' own dates are when their media was scanned — an old movie added
-- today has to report today), hence a row of its own.
--
-- The row's absence is the answer for a playlist nothing was ever added to:
-- the reference omits the member there instead of publishing the zero time, so
-- a playlist created empty and never filled answers no member (measured).
--
-- Written by the add paths only (create with entries, the add-entries route,
-- and a replace that leaves entries behind); the keys cascade with the item,
-- so deleting a playlist leaves nothing here.
CREATE TABLE playlist_last_added (
    playlist_id   TEXT NOT NULL PRIMARY KEY REFERENCES items(id) ON DELETE CASCADE,
    last_added_at TIMESTAMP NOT NULL
);
