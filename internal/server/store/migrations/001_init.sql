-- zeitly: Grundschema (Spec 7.1). Zeiten als Unix-Sekunden.

CREATE TABLE admin (
    id            INTEGER PRIMARY KEY,
    name          TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    created_at    INTEGER NOT NULL
);

CREATE TABLE admin_session (
    token_hash TEXT PRIMARY KEY,
    admin_id   INTEGER NOT NULL REFERENCES admin(id) ON DELETE CASCADE,
    csrf       TEXT NOT NULL,
    expires_at INTEGER NOT NULL
);

CREATE TABLE person (
    id                INTEGER PRIMARY KEY,
    name              TEXT NOT NULL,
    reset_hhmm        TEXT NOT NULL DEFAULT '04:00',
    net_lock          INTEGER NOT NULL DEFAULT 0,
    no_admin          INTEGER NOT NULL DEFAULT 0,
    updates_allowed   INTEGER NOT NULL DEFAULT 0,
    net_grace_sec     INTEGER NOT NULL DEFAULT 120,
    net_countdown_sec INTEGER NOT NULL DEFAULT 900,
    created_at        INTEGER NOT NULL
);

-- Eine Tabelle statt einer Spalte, damit Wochenbudgets ohne Umbau dazukommen.
CREATE TABLE budget_rule (
    person_id INTEGER NOT NULL REFERENCES person(id) ON DELETE CASCADE,
    kind      TEXT NOT NULL DEFAULT 'daily',
    minutes   INTEGER, -- NULL = kein Limit
    PRIMARY KEY (person_id, kind)
);

CREATE TABLE device (
    id            INTEGER PRIMARY KEY,
    hostname      TEXT NOT NULL,
    ssh_host      TEXT NOT NULL DEFAULT '',
    ssh_user      TEXT NOT NULL DEFAULT '',
    token_hash    TEXT NOT NULL UNIQUE,
    agent_version TEXT NOT NULL DEFAULT '',
    last_seen     INTEGER NOT NULL DEFAULT 0,
    auto_updates  INTEGER NOT NULL DEFAULT 0,
    parts_json    TEXT NOT NULL DEFAULT '[]',
    created_at    INTEGER NOT NULL
);

CREATE TABLE account (
    device_id INTEGER NOT NULL REFERENCES device(id) ON DELETE CASCADE,
    uid       INTEGER NOT NULL,
    username  TEXT NOT NULL,
    shell     TEXT NOT NULL DEFAULT '',
    person_id INTEGER REFERENCES person(id) ON DELETE SET NULL, -- NULL = nicht verwaltet
    decided   INTEGER NOT NULL DEFAULT 0, -- 0 = neu, noch nicht zugeordnet
    PRIMARY KEY (device_id, uid)
);

CREATE TABLE app (
    key  TEXT PRIMARY KEY,
    name TEXT NOT NULL
);

CREATE TABLE app_rule (
    id            INTEGER PRIMARY KEY,
    key           TEXT NOT NULL,
    name          TEXT NOT NULL,
    scope_prefix  TEXT NOT NULL DEFAULT '',
    cmdline_regex TEXT NOT NULL
);

-- Eine Zeile pro gemeldeter Minute und Konto. person_id wird beim Eintragen
-- festgehalten, damit der Verlauf bei späteren Umzuordnungen stimmt.
CREATE TABLE usage_minute (
    device_id INTEGER NOT NULL REFERENCES device(id) ON DELETE CASCADE,
    uid       INTEGER NOT NULL,
    minute    INTEGER NOT NULL,
    person_id INTEGER REFERENCES person(id) ON DELETE SET NULL,
    UNIQUE (device_id, uid, minute)
);
CREATE INDEX usage_minute_person ON usage_minute(person_id, minute);

CREATE TABLE usage_minute_app (
    device_id INTEGER NOT NULL REFERENCES device(id) ON DELETE CASCADE,
    uid       INTEGER NOT NULL,
    minute    INTEGER NOT NULL,
    app_key   TEXT NOT NULL,
    person_id INTEGER REFERENCES person(id) ON DELETE SET NULL,
    UNIQUE (device_id, uid, minute, app_key)
);
CREATE INDEX usage_minute_app_person ON usage_minute_app(person_id, minute);

-- Tagessummen nach 30 Tagen. app_key '_total' = Gesamtzeit der Person.
CREATE TABLE usage_day (
    person_id INTEGER NOT NULL REFERENCES person(id) ON DELETE CASCADE,
    day_start INTEGER NOT NULL,
    app_key   TEXT NOT NULL,
    minutes   INTEGER NOT NULL,
    PRIMARY KEY (person_id, day_start, app_key)
);

CREATE TABLE "grant" (
    id         INTEGER PRIMARY KEY,
    person_id  INTEGER NOT NULL REFERENCES person(id) ON DELETE CASCADE,
    day_start  INTEGER NOT NULL,
    minutes    INTEGER NOT NULL,
    reason     TEXT NOT NULL DEFAULT '',
    by         TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);
CREATE INDEX grant_person ON "grant"(person_id, day_start);

CREATE TABLE lock (
    id         INTEGER PRIMARY KEY,
    person_id  INTEGER NOT NULL REFERENCES person(id) ON DELETE CASCADE,
    from_at    INTEGER NOT NULL,
    until      INTEGER, -- NULL = bis Freigabe
    by         TEXT NOT NULL DEFAULT '',
    cleared_at INTEGER
);
CREATE INDEX lock_person ON lock(person_id);

CREATE TABLE request (
    id           INTEGER PRIMARY KEY,
    person_id    INTEGER NOT NULL REFERENCES person(id) ON DELETE CASCADE,
    device_id    INTEGER NOT NULL REFERENCES device(id) ON DELETE CASCADE,
    uid          INTEGER NOT NULL,
    minutes      INTEGER NOT NULL,
    reason       TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL DEFAULT 'open', -- open | approved | denied | expired
    granted_min  INTEGER NOT NULL DEFAULT 0,
    decided_by   TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL,
    decided_at   INTEGER,
    delivered_at INTEGER -- Entscheidung an den Agenten übermittelt
);
CREATE INDEX request_person ON request(person_id, status);

CREATE TABLE action_token (
    token_hash TEXT PRIMARY KEY,
    request_id INTEGER NOT NULL REFERENCES request(id) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL
);

CREATE TABLE event (
    id        INTEGER PRIMARY KEY,
    device_id INTEGER NOT NULL REFERENCES device(id) ON DELETE CASCADE,
    ext_id    TEXT NOT NULL,
    kind      TEXT NOT NULL,
    at        INTEGER NOT NULL,
    data_json TEXT NOT NULL DEFAULT '{}',
    UNIQUE (device_id, ext_id)
);
CREATE INDEX event_device ON event(device_id, at);

CREATE TABLE setting (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
