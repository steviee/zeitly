-- Optional limits for time requests per person (spec more-time 7).
ALTER TABLE person ADD COLUMN request_daily_max INTEGER NOT NULL DEFAULT 0;    -- 0 = unlimited
ALTER TABLE person ADD COLUMN request_cooldown_min INTEGER NOT NULL DEFAULT 0; -- pause after a denial, 0 = none
ALTER TABLE person ADD COLUMN requests_off_until INTEGER NOT NULL DEFAULT 0;   -- "No more requests today"
