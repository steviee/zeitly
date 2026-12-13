-- Agents installed from a package (AUR) update with the system, not from the server.
ALTER TABLE device ADD COLUMN packaged INTEGER NOT NULL DEFAULT 0;
