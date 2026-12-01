-- Server language for push notifications and the pages behind their action
-- links. New installations store the language of the browser that runs the
-- setup. Installations that already have a parent login were German-only
-- before, so they keep German.
INSERT OR IGNORE INTO setting(key, value)
    SELECT 'language', 'de' WHERE EXISTS (SELECT 1 FROM admin);
