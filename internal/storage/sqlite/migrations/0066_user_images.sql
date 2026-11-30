-- The profile picture of an account. Its own table for the reason
-- person_images (0064) and library_images (0063) are: image_refs.item_id is a
-- foreign key into items(id), and a user is not a catalog item, so there is no
-- items row to hang an avatar on.
--
-- path/tag/width/height/size mirror image_refs: a pointer to a file on disk,
-- never the bytes. The tag is the cache-busting value a client puts in the
-- image URL; it is written fresh on every upload (even of identical bytes), so
-- a re-upload is always visible to a client holding the old one.
--
-- One picture per account, so user_id is the whole identity.
CREATE TABLE user_images (
    user_id TEXT PRIMARY KEY,
    path    TEXT NOT NULL DEFAULT '',
    tag     TEXT NOT NULL DEFAULT '',
    width   INTEGER NOT NULL DEFAULT 0,
    height  INTEGER NOT NULL DEFAULT 0,
    size    INTEGER NOT NULL DEFAULT 0
);
