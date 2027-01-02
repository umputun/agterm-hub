-- where the adapter goes on and how the last check went. It has one row
CREATE TABLE feed (
    id      INTEGER PRIMARY KEY CHECK (id = 1),
    command TEXT NOT NULL DEFAULT '', -- the one the cursor is from
    cursor  TEXT NOT NULL DEFAULT '',
    user    TEXT NOT NULL DEFAULT '', -- what others call the user there
    brought REAL NOT NULL DEFAULT 0, -- when the last check began whose messages were kept
    checked REAL NOT NULL DEFAULT 0, -- when the last check that worked began
    error   TEXT NOT NULL DEFAULT '',
    opened  INTEGER NOT NULL DEFAULT 0 -- the user opened the list once
);
INSERT INTO feed (id) VALUES (1);

CREATE TABLE chats (
    id     TEXT PRIMARY KEY,
    name   TEXT NOT NULL,
    kind   TEXT NOT NULL,
    failed INTEGER NOT NULL DEFAULT 0, -- answers of the judge in a row that could not be used
    tried  REAL NOT NULL DEFAULT 0, -- when the judge was last asked
    read   REAL NOT NULL DEFAULT 0 -- up to when the judge knows all of it
);

CREATE TABLE posts (
    chat    TEXT NOT NULL,
    id      TEXT NOT NULL,
    thread  TEXT NOT NULL, -- the post it answers, which need not be here
    author  TEXT NOT NULL,
    mine    INTEGER NOT NULL,
    at      REAL NOT NULL,
    text    TEXT NOT NULL,
    link    TEXT NOT NULL,
    files   TEXT NOT NULL, -- names, as JSON
    deleted INTEGER NOT NULL,
    news    INTEGER NOT NULL, -- no judge has read it as it is now
    PRIMARY KEY (chat, id)
);
CREATE INDEX posts_news ON posts (chat) WHERE news = 1;
CREATE INDEX posts_thread ON posts (chat, thread);

-- a number never changes and is never used again, since tasks and drafts go by it
CREATE TABLE requests (
    number    INTEGER PRIMARY KEY AUTOINCREMENT,
    chat      TEXT NOT NULL,
    title     TEXT NOT NULL,
    summary   TEXT NOT NULL,
    next      TEXT NOT NULL,
    action    TEXT NOT NULL,
    owes      TEXT NOT NULL,
    suggested TEXT NOT NULL, -- the folder of the project the judge named
    picked    TEXT NOT NULL DEFAULT '', -- the one the user chose
    version   INTEGER NOT NULL DEFAULT 1, -- it goes up when others write on it
    held      REAL NOT NULL DEFAULT 0, -- until when it waits for the rest of it, 0 once it shows
    closed    REAL NOT NULL DEFAULT 0
);
CREATE INDEX requests_chat ON requests (chat);

CREATE TABLE request_posts (
    request INTEGER NOT NULL,
    post    TEXT NOT NULL,
    PRIMARY KEY (request, post)
);
CREATE INDEX request_posts_post ON request_posts (post);

-- the version of a request that was seen in a window
CREATE TABLE looked (
    window  TEXT NOT NULL,
    request INTEGER NOT NULL,
    version INTEGER NOT NULL,
    PRIMARY KEY (window, request)
);

-- a request is hidden for as long as it has the version it was hidden at
CREATE TABLE hides (
    request INTEGER PRIMARY KEY,
    version INTEGER NOT NULL,
    at      REAL NOT NULL
);
