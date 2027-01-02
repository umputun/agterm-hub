-- the last read of a repo, and at GitLab of a host
CREATE TABLE reports (
    forge     TEXT NOT NULL,
    repo      TEXT NOT NULL,
    cwd       TEXT NOT NULL,
    inventory TEXT NOT NULL DEFAULT '', -- the open items as they were just before it
    read_at   REAL NOT NULL DEFAULT 0,
    error     TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (forge, repo)
);

-- an id never changes, since drafts and what the user looked at go by it
CREATE TABLE items (
    id      INTEGER PRIMARY KEY AUTOINCREMENT,
    forge   TEXT NOT NULL,
    host    TEXT NOT NULL,
    repo    TEXT NOT NULL,
    kind    TEXT NOT NULL,
    number  INTEGER NOT NULL,
    cwd     TEXT NOT NULL,
    title   TEXT NOT NULL,
    url     TEXT NOT NULL,
    author  TEXT NOT NULL,
    section TEXT NOT NULL,
    reason  TEXT NOT NULL,
    more    TEXT NOT NULL,
    action  TEXT NOT NULL,
    owes    TEXT NOT NULL,
    at      REAL NOT NULL,
    changed TEXT NOT NULL,
    thread  TEXT NOT NULL,
    uploads TEXT NOT NULL,
    left_at REAL NOT NULL DEFAULT 0, -- when it was gone from the list of its forge, 0 while it is there
    UNIQUE (host, repo, kind, number)
);

-- what the judge said last of an item, also of one it kept off the list
CREATE TABLE verdicts (
    item    TEXT PRIMARY KEY,
    text    TEXT NOT NULL, -- a checksum of what the judge was told of the item
    rules   TEXT NOT NULL, -- one of the judge, its model and its texts
    verdict TEXT NOT NULL,
    used    REAL NOT NULL -- to a day
);

-- the thread of an issue at GitLab, as it was at the update time the issue had then
CREATE TABLE threads (
    item    TEXT PRIMARY KEY,
    updated TEXT NOT NULL,
    events  TEXT NOT NULL
);

CREATE TABLE checks (
    forge   TEXT PRIMARY KEY,
    checked REAL NOT NULL DEFAULT 0, -- when the last one that worked began
    error   TEXT NOT NULL DEFAULT ''
);

CREATE TABLE months (
    forge TEXT PRIMARY KEY,
    tried REAL NOT NULL,
    data  TEXT NOT NULL DEFAULT 'null'
);

-- the version of an item that was seen in a window
CREATE TABLE looked (
    window  TEXT NOT NULL,
    item    INTEGER NOT NULL,
    changed TEXT NOT NULL,
    PRIMARY KEY (window, item)
);

-- an item is hidden for as long as it has the version it was hidden at
CREATE TABLE hides (
    item    INTEGER PRIMARY KEY,
    changed TEXT NOT NULL
);
