CREATE TABLE media_segments (
    id          TEXT PRIMARY KEY,
    item_id     TEXT NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    type        INTEGER NOT NULL,
    start_ticks INTEGER NOT NULL,
    end_ticks   INTEGER NOT NULL,
    provider    TEXT NOT NULL,
    CHECK (end_ticks >= start_ticks)
);
CREATE INDEX idx_media_segments_item_type ON media_segments(item_id, type);
CREATE INDEX idx_media_segments_item_start ON media_segments(item_id, start_ticks);
CREATE INDEX idx_media_segments_item_provider ON media_segments(item_id, provider);
