package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"browser-tab/internal/model"

	_ "modernc.org/sqlite"
)

// Store wraps the SQLite database. Every connection is opened with the
// connection PRAGMAs from docs/sqlite-schema.md §2.
type Store struct {
	db *sql.DB
}

// Open creates (if needed) and migrates the database at path. Parent
// directories are created automatically.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create db directory: %w", err)
	}
	dsn := "file:" + path +
		"?_pragma=foreign_keys(1)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=synchronous(NORMAL)" +
		"&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

// Close closes the underlying database.
func (s *Store) Close() error {
	return s.db.Close()
}

// migrate applies migrations in order when the meta table is absent.
func (s *Store) migrate() error {
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='meta'`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		for i, m := range migrations {
			if _, err := s.db.Exec(m); err != nil {
				return fmt.Errorf("migration %d: %w", i+1, err)
			}
		}
		return nil
	}
	// meta exists: schema already initialised. Future versions compare the
	// recorded version against pending migrations here.
	return nil
}

// UpsertLink inserts a link or, on URL conflict, bumps seen_count and
// merges title/origin per docs/sqlite-schema.md §4.2. Returns the row id
// and whether this call inserted a new row.
func (s *Store) UpsertLink(l model.Link) (int64, bool, error) {
	var id, seen int64
	err := s.db.QueryRow(`
		INSERT INTO links (url, raw_url, scheme, host, port, title, origin)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(url) DO UPDATE SET
			seen_count   = links.seen_count + 1,
			last_seen_at = datetime('now'),
			title        = COALESCE(NULLIF(excluded.title, ''), links.title),
			origin       = CASE WHEN links.origin = 'manual' THEN excluded.origin
			                    ELSE links.origin END
		RETURNING id, seen_count`,
		l.URL, l.RawURL, l.Scheme, l.Host, l.Port, l.Title, l.Origin,
	).Scan(&id, &seen)
	if err != nil {
		return 0, false, fmt.Errorf("upsert link: %w", err)
	}
	return id, seen == 1, nil
}

// AddTags attaches tags to a link. Names are lowercased and deduplicated
// in the application layer; the database NOCASE unique index backs them.
func (s *Store) AddTags(linkID int64, names []string) error {
	seen := map[string]bool{}
	for _, raw := range names {
		n := strings.ToLower(strings.TrimSpace(raw))
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		if _, err := s.db.Exec(`INSERT INTO tags(name) VALUES (?) ON CONFLICT(name) DO NOTHING`, n); err != nil {
			return fmt.Errorf("insert tag %q: %w", n, err)
		}
		if _, err := s.db.Exec(`INSERT OR IGNORE INTO link_tags(link_id, tag_id) SELECT ?, id FROM tags WHERE name = ?`, linkID, n); err != nil {
			return fmt.Errorf("link tag %q: %w", n, err)
		}
	}
	return nil
}

// CountLinks returns the total number of stored links.
func (s *Store) CountLinks() (int64, error) {
	var n int64
	if err := s.db.QueryRow(`SELECT count(*) FROM links`).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

// CountLinkTags returns the number of link↔tag mappings.
func (s *Store) CountLinkTags() (int64, error) {
	var n int64
	if err := s.db.QueryRow(`SELECT count(*) FROM link_tags`).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

// RecordExtraction appends one audit row to extractions.
func (s *Store) RecordExtraction(e model.Extraction) error {
	_, err := s.db.Exec(`INSERT INTO extractions (source, mode, input_len, link_count) VALUES (?, ?, ?, ?)`,
		e.Source, e.Mode, e.InputLen, e.LinkCount)
	if err != nil {
		return fmt.Errorf("record extraction: %w", err)
	}
	return nil
}
