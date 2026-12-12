-- Messages from the parents to a kid (messages spec).
CREATE TABLE message (
    id              INTEGER PRIMARY KEY,
    person_id       INTEGER NOT NULL REFERENCES person(id) ON DELETE CASCADE,
    text            TEXT NOT NULL,
    ack_required    INTEGER NOT NULL DEFAULT 0,
    sound           INTEGER NOT NULL DEFAULT 0,
    sent_by         TEXT NOT NULL DEFAULT '',
    sent_at         INTEGER NOT NULL,
    expires_at      INTEGER NOT NULL,
    withdrawn_at    INTEGER,
    shown_at        INTEGER,
    shown_device_id INTEGER REFERENCES device(id) ON DELETE SET NULL,
    acked_at        INTEGER,
    acked_device_id INTEGER REFERENCES device(id) ON DELETE SET NULL
);
CREATE INDEX message_person ON message(person_id, sent_at);
