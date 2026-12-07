-- Sessions become visible and revocable per device (PWA spec 2.1): an id
-- to address them, when they started and were last used, and the browser.
-- The table is rebuilt because SQLite cannot add an AUTOINCREMENT key.
CREATE TABLE admin_session_new (
    id         INTEGER PRIMARY KEY,
    token_hash TEXT NOT NULL UNIQUE,
    admin_id   INTEGER NOT NULL REFERENCES admin(id) ON DELETE CASCADE,
    csrf       TEXT NOT NULL,
    expires_at INTEGER NOT NULL,
    created_at INTEGER NOT NULL DEFAULT 0,
    last_seen  INTEGER NOT NULL DEFAULT 0,
    user_agent TEXT NOT NULL DEFAULT ''
);
INSERT INTO admin_session_new(token_hash, admin_id, csrf, expires_at)
    SELECT token_hash, admin_id, csrf, expires_at FROM admin_session;
DROP TABLE admin_session;
ALTER TABLE admin_session_new RENAME TO admin_session;
