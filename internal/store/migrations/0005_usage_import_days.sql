CREATE TABLE usage_import_days (
    batch_id INTEGER NOT NULL REFERENCES usage_imports(id) ON DELETE CASCADE,
    day TEXT NOT NULL,
    rows_count INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (batch_id, day)
);

CREATE INDEX idx_usage_import_days_day ON usage_import_days(day);

INSERT OR IGNORE INTO usage_import_days(batch_id, day, rows_count)
SELECT batch_id, day, 0 FROM usage_import_hourly GROUP BY batch_id, day;
