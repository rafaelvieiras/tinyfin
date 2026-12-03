-- The names an item carries, one row each, so a search can ask "which items
-- carry this name" instead of walking every item and expanding its JSON.
--
-- The names half of the search-hints union used to group every name in the
-- catalog on every request (2.2 s on the host that serves production, 628 ms
-- on a fast desktop with the same data): the candidate set was the whole
-- catalog even when the term matched a handful of names. With this table the
-- matched names come from named_items.search_key and only their carriers are
-- visited, through the index this primary key provides.
--
-- name is the spelling the item used and name_lower the key the group uses;
-- both are compared with SQLite's lower(), which is what the grouping used
-- before, so the answers do not change.
--
-- Rows follow their item (ON DELETE CASCADE) and are rewritten by
-- registerNamed when an item's names change.
CREATE TABLE item_names (
    kind       TEXT NOT NULL,
    name_lower TEXT NOT NULL,
    name       TEXT NOT NULL,
    item_id    TEXT NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    PRIMARY KEY (kind, name_lower, item_id)
);

CREATE INDEX idx_item_names_item ON item_names(item_id);

-- Fill it for a database that predates the table: the same names the write
-- path takes from an item, read back out of the stored JSON. A name that only
-- differs in case becomes several rows here (one per spelling), which is what
-- MIN(name) over the group needs.
INSERT OR IGNORE INTO item_names (kind, name_lower, name, item_id)
SELECT 'Genre', lower(je.value), je.value, items.id
FROM items, json_each(items.genres) je WHERE je.value <> '';

INSERT OR IGNORE INTO item_names (kind, name_lower, name, item_id)
SELECT 'Studio', lower(je.value), je.value, items.id
FROM items, json_each(items.studios) je WHERE je.value <> '';

INSERT OR IGNORE INTO item_names (kind, name_lower, name, item_id)
SELECT 'Person', lower(json_extract(je.value, '$.Name')), json_extract(je.value, '$.Name'), items.id
FROM items, json_each(items.people) je
WHERE COALESCE(json_extract(je.value, '$.Name'), '') <> '';
