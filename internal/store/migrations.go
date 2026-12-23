package store

// Schema version 1 DDL, verbatim from docs/sqlite-schema.md §3.
const migration0001 = `
CREATE TABLE IF NOT EXISTS meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS links (
  id               INTEGER PRIMARY KEY AUTOINCREMENT,
  url              TEXT    NOT NULL UNIQUE,
  raw_url          TEXT,
  scheme           TEXT,
  host             TEXT,
  port             INTEGER,
  title            TEXT,
  note             TEXT,
  freq             INTEGER NOT NULL DEFAULT 0,
  seen_count       INTEGER NOT NULL DEFAULT 1,
  origin           TEXT    NOT NULL DEFAULT 'manual',
  first_seen_at    TEXT    NOT NULL DEFAULT (datetime('now')),
  last_seen_at     TEXT    NOT NULL DEFAULT (datetime('now')),
  last_accessed_at TEXT,
  created_at       TEXT    NOT NULL DEFAULT (datetime('now')),
  updated_at       TEXT    NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX IF NOT EXISTS idx_links_host     ON links(host);
CREATE INDEX IF NOT EXISTS idx_links_freq     ON links(freq DESC);
CREATE INDEX IF NOT EXISTS idx_links_accessed ON links(last_accessed_at DESC);
CREATE INDEX IF NOT EXISTS idx_links_created  ON links(created_at DESC);

CREATE TRIGGER IF NOT EXISTS trg_links_updated_at
AFTER UPDATE ON links
BEGIN
  UPDATE links SET updated_at = datetime('now') WHERE id = NEW.id;
END;

CREATE TABLE IF NOT EXISTS tags (
  id   INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL UNIQUE COLLATE NOCASE
);

CREATE TABLE IF NOT EXISTS link_tags (
  link_id INTEGER NOT NULL REFERENCES links(id) ON DELETE CASCADE,
  tag_id  INTEGER NOT NULL REFERENCES tags(id)  ON DELETE CASCADE,
  PRIMARY KEY (link_id, tag_id)
) WITHOUT ROWID;

CREATE INDEX IF NOT EXISTS idx_link_tags_tag ON link_tags(tag_id);

CREATE TRIGGER IF NOT EXISTS trg_tags_cleanup
AFTER DELETE ON link_tags
BEGIN
  DELETE FROM tags WHERE id = OLD.tag_id
    AND NOT EXISTS (SELECT 1 FROM link_tags WHERE tag_id = OLD.tag_id);
END;

CREATE TABLE IF NOT EXISTS extractions (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  source     TEXT,
  mode       TEXT    NOT NULL,
  input_len  INTEGER,
  link_count INTEGER,
  created_at TEXT    NOT NULL DEFAULT (datetime('now'))
);

INSERT INTO meta(key, value) VALUES ('schema_version', '1');
`

// migrations are applied in order when the database is first created.
// Future schema changes append new migration steps here (see §7 of the
// schema doc) and bump the version recorded in meta.
var migrations = []string{migration0001}
