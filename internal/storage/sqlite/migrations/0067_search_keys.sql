-- Folded search keys, stored instead of computed per row per request.
--
-- The search-hints predicate is a substring match over the folded form of a
-- name (search.hints.R3), and folding is a Go function registered on the
-- connection, so `instr(search_key(items.name), ?)` called back into Go three
-- times for every row of the catalog on every request and no index could ever
-- serve it. Storing the folded key in a column makes the comparison plain
-- SQLite work; the fold itself does not change, and these columns are a cache
-- of it — never a second definition.
--
-- named_items.search_key is the pre-filter of the names half of the union: it
-- turns "group every name in the catalog by its lower-cased form" into "group
-- the names that match".
--
-- SQL cannot call the Go fold, so the columns start empty and are filled once
-- by ensureSearchKeys when the store opens (internal/storage/sqlite/search_keys.go).
ALTER TABLE items ADD COLUMN name_key TEXT NOT NULL DEFAULT '';
ALTER TABLE items ADD COLUMN original_title_key TEXT NOT NULL DEFAULT '';
ALTER TABLE named_items ADD COLUMN search_key TEXT NOT NULL DEFAULT '';
