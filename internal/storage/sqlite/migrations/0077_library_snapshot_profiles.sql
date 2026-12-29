-- Bounded quality profiles on daily library snapshots (docs/24, D30, DIV-68).
--
-- Two nullable JSON columns hold bounded resolution and video_codec item
-- counts per library and UTC day. NULL marks a row written before profile
-- capture (migration 0076) so a read route can report missing profile data
-- honestly; new rows always store at least '{}'.
ALTER TABLE library_snapshot_daily ADD COLUMN resolution_profile TEXT DEFAULT NULL;
ALTER TABLE library_snapshot_daily ADD COLUMN video_codec_profile TEXT DEFAULT NULL;
