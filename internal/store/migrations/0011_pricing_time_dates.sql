ALTER TABLE pricing_time_rules ADD COLUMN start_date TEXT NOT NULL DEFAULT '';
ALTER TABLE pricing_time_rules ADD COLUMN end_date TEXT NOT NULL DEFAULT '';
ALTER TABLE pricing_time_rules ADD COLUMN all_day INTEGER NOT NULL DEFAULT 0;

ALTER TABLE requests ADD COLUMN local_day TEXT NOT NULL DEFAULT '';
ALTER TABLE usage_import_hourly ADD COLUMN local_day TEXT NOT NULL DEFAULT '';
