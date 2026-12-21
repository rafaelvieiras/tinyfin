-- Where an episode of season 0 airs relative to the regular run.
--
-- Kodi's episode .nfo carries <airsbefore_season>/<airsbefore_episode>/<airsafter_season>.
-- The reference interleaves a season 0 special that carries the before/after
-- season position into a series' episode order for GET /Shows/NextUp, so the
-- scan keeps the three numbers alongside the episode's own season and index.
ALTER TABLE items ADD COLUMN airs_before_season_number INTEGER;
ALTER TABLE items ADD COLUMN airs_before_episode_number INTEGER;
ALTER TABLE items ADD COLUMN airs_after_season_number INTEGER;
