CREATE TABLE games (
    id         TEXT PRIMARY KEY,
    board      TEXT NOT NULL,
    turn       TEXT NOT NULL,
    status     TEXT NOT NULL,
    x_session  TEXT,
    o_session  TEXT,
    version    INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE sessions (
    id         TEXT PRIMARY KEY,
    game_id    TEXT NOT NULL REFERENCES games(id) ON DELETE CASCADE,
    role       TEXT NOT NULL CHECK (role IN ('X', 'O')),
    expires_at INTEGER NOT NULL,
    created_at INTEGER NOT NULL
);

CREATE INDEX sessions_game_id ON sessions(game_id);
