CREATE TABLE pricing_time_rules (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL DEFAULT '',
    model TEXT NOT NULL,
    weekdays INTEGER NOT NULL DEFAULT 127,
    start_minute INTEGER NOT NULL,
    end_minute INTEGER NOT NULL,
    multiplier REAL NOT NULL DEFAULT 1.0,
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE INDEX idx_pricing_time_rules_model ON pricing_time_rules(model);

ALTER TABLE requests ADD COLUMN local_minute_of_week INTEGER NOT NULL DEFAULT -1;
ALTER TABLE usage_import_hourly ADD COLUMN local_minute_of_week INTEGER NOT NULL DEFAULT -1;
