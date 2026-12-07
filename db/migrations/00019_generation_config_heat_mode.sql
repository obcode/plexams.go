-- Repair a generation config that was stored with an empty room heat mode.
--
-- The save mutation did not copy the room-planning settings, so every save wrote
-- roomHeatMode as "" -- and the enum refuses an empty value when the stored json is
-- decoded, which made the whole config unreadable (and with it every page and run
-- that loads it). The mutation is fixed; this puts a config that was already saved
-- that way back to the default. The room weights stored as 0 next to it need no
-- repair: reading backfills them from the defaults.

-- +goose Up

update generation_config
   set config = jsonb_set(config, '{roomHeatMode}', '"AUTO"')
 where coalesce(config ->> 'roomHeatMode', '') = '';

-- +goose Down

select 1;
