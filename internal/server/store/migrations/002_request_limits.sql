-- Optionale Grenzen für Zeitanfragen pro Person (Spec mehr-zeit 7).
ALTER TABLE person ADD COLUMN request_daily_max INTEGER NOT NULL DEFAULT 0;    -- 0 = unbegrenzt
ALTER TABLE person ADD COLUMN request_cooldown_min INTEGER NOT NULL DEFAULT 0; -- Pause nach Ablehnung, 0 = keine
ALTER TABLE person ADD COLUMN requests_off_until INTEGER NOT NULL DEFAULT 0;   -- „Heute keine Anfragen mehr“
