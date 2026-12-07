-- Time windows per person and weekday (docs/specs/2026-12-07-time-windows.md).
-- A weekday without rows is allowed all day.
CREATE TABLE time_window (
    person_id INTEGER NOT NULL REFERENCES person(id) ON DELETE CASCADE,
    weekday   INTEGER NOT NULL CHECK (weekday BETWEEN 0 AND 6), -- 0 = Sunday (time.Weekday)
    from_min  INTEGER NOT NULL CHECK (from_min BETWEEN 0 AND 1439),
    to_min    INTEGER NOT NULL CHECK (to_min BETWEEN 1 AND 1440),
    CHECK (from_min < to_min),
    PRIMARY KEY (person_id, weekday, from_min)
);

-- A grant after or near the end of a window also opens the windows until
-- this time (Unix seconds); NULL = no extension.
ALTER TABLE "grant" ADD COLUMN window_until INTEGER;
