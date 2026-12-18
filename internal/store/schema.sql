CREATE TABLE IF NOT EXISTS foods (
    id   TEXT PRIMARY KEY,
    name TEXT NOT NULL
);

-- Keys live on the entry row, not in a separate table: entries never change
-- and keys never expire, so the entry row is the replay answer.
CREATE TABLE IF NOT EXISTS entries (
    id              INTEGER PRIMARY KEY,
    idempotency_key TEXT NOT NULL UNIQUE,
    food_id         TEXT NOT NULL REFERENCES foods(id),
    servings        REAL NOT NULL,
    eaten_at        TEXT NOT NULL, -- as sent; retry matching compares this string
    eaten_at_utc    TEXT NOT NULL, -- fixed-width UTC, so text order is time order
    created_at      TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS entries_eaten_at_utc ON entries (eaten_at_utc);

INSERT OR IGNORE INTO foods (id, name) VALUES
    ('apple',          'Apple'),
    ('banana',         'Banana'),
    ('brown_rice',     'Brown rice'),
    ('greek_yogurt',   'Greek yogurt'),
    ('oatmeal',        'Oatmeal');
