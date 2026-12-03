-- One row per one-time data fill that only Go can do.
--
-- Migrations are SQL, but some columns are a Go function's output: the folded
-- search keys (migration 0067) are filled by ensureSearchKeys at startup. "Is
-- this database filled?" cannot be asked as "does any row still have an empty
-- key", because a name made only of punctuation (a music album called
-- `<|°_°|>`, an episode called `/`) folds to an empty key and would make the
-- question true forever — a full pass over the catalog on every start.
CREATE TABLE store_state (
    key   TEXT NOT NULL PRIMARY KEY,
    value TEXT NOT NULL
);
