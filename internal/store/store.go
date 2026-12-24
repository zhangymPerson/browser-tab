package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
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
	// meta exists: apply the migrations recorded after the stored version.
	var version int
	if err := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&version); err != nil {
		return fmt.Errorf("read schema_version: %w", err)
	}
	for i := version; i < len(migrations); i++ {
		if _, err := s.db.Exec(migrations[i]); err != nil {
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
	}
	return nil
}

// UpsertLink inserts a link or, on URL conflict, bumps seen_count and
// merges title/origin per docs/sqlite-schema.md §4.2. Returns the row id
// and whether this call inserted a new row. Insert and update are two
// statements so "newly inserted" is exact (comparing seen_count==1 lied
// for links that existed but had never been counted twice).
func (s *Store) UpsertLink(l model.Link) (int64, bool, error) {
	id, inserted, err := s.insertLink(l)
	if err != nil || inserted {
		return id, inserted, err
	}
	err = s.db.QueryRow(`
		UPDATE links SET
			seen_count   = seen_count + 1,
			last_seen_at = datetime('now'),
			title        = COALESCE(NULLIF(?, ''), title),
			origin       = CASE WHEN ? = 'manual' OR origin = 'manual' THEN 'manual' ELSE origin END
		WHERE url = ?
		RETURNING id`, l.Title, l.Origin, l.URL).Scan(&id)
	if err != nil {
		return 0, false, fmt.Errorf("update link: %w", err)
	}
	return id, false, nil
}

// insertLink performs the INSERT half of the upserts, reporting whether a
// new row appeared (false means the URL already existed).
func (s *Store) insertLink(l model.Link) (int64, bool, error) {
	res, err := s.db.Exec(`
		INSERT INTO links (url, raw_url, scheme, host, port, title, origin)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(url) DO NOTHING`,
		l.URL, l.RawURL, l.Scheme, l.Host, l.Port, l.Title, l.Origin)
	if err != nil {
		return 0, false, fmt.Errorf("insert link: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, false, fmt.Errorf("insert link: %w", err)
	}
	if n == 0 {
		return 0, false, nil
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, false, fmt.Errorf("insert link: %w", err)
	}
	return id, true, nil
}

// UpsertImported writes one bookmarked link. Unlike UpsertLink it models
// an import rather than a use: a repeated import overwrites the stored
// title/origin (imports cover earlier imports, "manual" still wins) and
// does not bump seen_count, so re-importing the same file is idempotent.
func (s *Store) UpsertImported(l model.Link) (int64, bool, error) {
	id, inserted, err := s.insertLink(l)
	if err != nil || inserted {
		return id, inserted, err
	}
	err = s.db.QueryRow(`
		UPDATE links SET
			raw_url      = ?,
			scheme       = ?,
			host         = ?,
			port         = ?,
			last_seen_at = datetime('now'),
			title        = COALESCE(NULLIF(?, ''), title),
			origin       = CASE WHEN origin = 'manual' THEN 'manual' ELSE ? END
		WHERE url = ?
		RETURNING id`, l.RawURL, l.Scheme, l.Host, l.Port, l.Title, l.Origin, l.URL).Scan(&id)
	if err != nil {
		return 0, false, fmt.Errorf("update imported link: %w", err)
	}
	return id, false, nil
}

// AIAnalyzedURLs returns the URLs an LLM has already described, so an
// importer can skip work it has done before. Links only tagged by hand
// (`btab tag add`) are not in the set and stay eligible for analysis.
func (s *Store) AIAnalyzedURLs() (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT url FROM links WHERE ai_analyzed_at IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("query tagged urls: %w", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var url string
		if err := rows.Scan(&url); err != nil {
			return nil, err
		}
		out[url] = true
	}
	return out, rows.Err()
}

// UpdateTitle replaces a link's title (an empty string clears it). Used by
// `btab alter`.
func (s *Store) UpdateTitle(linkID int64, title string) error {
	res, err := s.db.Exec(`UPDATE links SET title = ? WHERE id = ?`, title, linkID)
	if err != nil {
		return fmt.Errorf("update title %d: %w", linkID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("链接不存在: %d", linkID)
	}
	return nil
}

// MarkAIAnalyzed records that an LLM has described this link, which is what
// `btab import` consults to avoid analysing the same bookmark twice.
func (s *Store) MarkAIAnalyzed(linkID int64) error {
	if _, err := s.db.Exec(`UPDATE links SET ai_analyzed_at = datetime('now') WHERE id = ?`, linkID); err != nil {
		return fmt.Errorf("mark analysed %d: %w", linkID, err)
	}
	return nil
}

// TagSource records who produced a link↔tag mapping. Provenance is what
// lets `btab import` tell "the LLM already described this link" from "the
// user tagged it by hand".
type TagSource string

const (
	TagSourceManual TagSource = "manual" // btab tag / --tag / bookmark data
	TagSourceAI     TagSource = "ai"     // LLM analysis
)

// SetTags makes names the link's complete tag set, dropping previous
// mappings; import uses it so a fresh analysis replaces stale tags.
// Names are lowercased and deduplicated.
func (s *Store) SetTags(linkID int64, names []string) error {
	if _, err := s.db.Exec(`DELETE FROM link_tags WHERE link_id = ?`, linkID); err != nil {
		return fmt.Errorf("clear tags for %d: %w", linkID, err)
	}
	return s.SetTagsAs(linkID, names, TagSourceManual)
}

// SetTagsAs replaces the link's whole tag set with names recorded as src.
func (s *Store) SetTagsAs(linkID int64, names []string, src TagSource) error {
	if _, err := s.db.Exec(`DELETE FROM link_tags WHERE link_id = ?`, linkID); err != nil {
		return fmt.Errorf("clear tags for %d: %w", linkID, err)
	}
	return s.TagAddAs(linkID, names, src)
}

// ReplaceTagsAs drops only the mappings that src produced, then adds names
// as src again — used by import so a re-analysis refreshes AI tags while
// leaving hand-made ones alone.
func (s *Store) ReplaceTagsAs(linkID int64, names []string, src TagSource) error {
	if _, err := s.db.Exec(`DELETE FROM link_tags WHERE link_id = ? AND source = ?`, linkID, string(src)); err != nil {
		return fmt.Errorf("clear %s tags for %d: %w", src, linkID, err)
	}
	return s.TagAddAs(linkID, names, src)
}

// AddTags attaches tags to a link. Names are lowercased and deduplicated
// in the application layer; the database NOCASE unique index backs them.
func (s *Store) AddTags(linkID int64, names []string) error {
	return s.TagAdd(linkID, names)
}

// TagAdd attaches manually-sourced tags to a link (lowercased, deduplicated).
func (s *Store) TagAdd(linkID int64, names []string) error {
	return s.TagAddAs(linkID, names, TagSourceManual)
}

// TagAddAs attaches tags recorded as coming from src. An existing mapping
// keeps its original source: a manual tag stays manual even when the LLM
// happens to produce the same name, so re-analysis never deletes a tag the
// user added by hand.
func (s *Store) TagAddAs(linkID int64, names []string, src TagSource) error {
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
		if _, err := s.db.Exec(`INSERT INTO link_tags(link_id, tag_id, source) SELECT ?, id, ? FROM tags WHERE name = ?
			ON CONFLICT(link_id, tag_id) DO NOTHING`, linkID, string(src), n); err != nil {
			return fmt.Errorf("link tag %q: %w", n, err)
		}
	}
	return nil
}

// TagRemove deletes the given link↔tag mappings. Orphaned tags are
// cleaned by the trg_tags_cleanup trigger. Returns the number of
// mappings removed.
func (s *Store) TagRemove(linkID int64, names []string) (int64, error) {
	var removed int64
	for _, raw := range names {
		n := strings.ToLower(strings.TrimSpace(raw))
		if n == "" {
			continue
		}
		res, err := s.db.Exec(`DELETE FROM link_tags WHERE link_id = ? AND tag_id IN (SELECT id FROM tags WHERE name = ?)`, linkID, n)
		if err != nil {
			return removed, fmt.Errorf("remove tag %q: %w", n, err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return removed, err
		}
		removed += affected
	}
	return removed, nil
}

// TagInfo is a tag together with who attached it.
type TagInfo struct {
	Name   string
	Source TagSource
}

// TagList returns a link's tags ascending by name, with their origin, so
// callers can show why import considers a link already analysed.
func (s *Store) TagList(linkID int64) ([]TagInfo, error) {
	rows, err := s.db.Query(`SELECT t.name, lt.source FROM link_tags lt
		JOIN tags t ON t.id = lt.tag_id WHERE lt.link_id = ?
		ORDER BY t.name COLLATE NOCASE ASC`, linkID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TagInfo
	for rows.Next() {
		var ti TagInfo
		if err := rows.Scan(&ti.Name, &ti.Source); err != nil {
			return nil, err
		}
		out = append(out, ti)
	}
	return out, rows.Err()
}

// Tags returns all tags of a link, ascending by name.
func (s *Store) Tags(linkID int64) ([]string, error) {
	list, err := s.TagList(linkID)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(list))
	for i, ti := range list {
		out[i] = ti.Name
	}
	return out, nil
}

// BumpFreq increments freq and refreshes last_accessed_at (used by
// `btab open` and by the freq-sort integration tests).
func (s *Store) BumpFreq(id int64) error {
	_, err := s.db.Exec(`UPDATE links SET freq = freq + 1, last_accessed_at = datetime('now') WHERE id = ?`, id)
	return err
}

// List returns links ordered per docs/sqlite-schema.md §5.3. sort ∈
// freq|recent|alpha (default freq). A non-empty tag filters to links
// carrying that tag; the caller lowercases it.
func (s *Store) List(sort, tag string) ([]model.LinkWithTags, error) {
	where := ""
	var args []any
	if tag != "" {
		where = ` WHERE l.id IN (SELECT lt.link_id FROM link_tags lt JOIN tags t ON t.id = lt.tag_id WHERE t.name = ?)`
		args = append(args, tag)
	}
	var order string
	switch sort {
	case "recent":
		order = `l.last_accessed_at DESC, l.created_at DESC`
	case "alpha":
		order = `l.url COLLATE NOCASE ASC`
	default:
		order = `l.freq DESC, l.last_accessed_at DESC, l.created_at DESC`
	}
	return s.queryLinks(where, args, order, 0)
}

// queryLinks runs the canonical link+tags SELECT. where (including the
// leading " WHERE" if non-empty), args, order and an optional LIMIT are
// caller-built.
func (s *Store) queryLinks(where string, args []any, order string, limit int) ([]model.LinkWithTags, error) {
	lim := ""
	if limit > 0 {
		lim = fmt.Sprintf(" LIMIT %d", limit)
	}
	q := `SELECT l.id, l.url, l.raw_url, l.scheme, l.host, l.port, l.title, l.note,
	l.freq, l.seen_count, l.origin, l.first_seen_at, l.last_seen_at,
	l.last_accessed_at, l.created_at, l.updated_at,
	COALESCE((SELECT GROUP_CONCAT(t.name, ',') FROM link_tags lt
		JOIN tags t ON t.id = lt.tag_id WHERE lt.link_id = l.id), '')
	FROM links l` + where + ` ORDER BY ` + order + lim
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.LinkWithTags
	for rows.Next() {
		lw, err := scanLink(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, lw)
	}
	return out, rows.Err()
}

// escapeLike escapes LIKE wildcards so % and _ match literally, paired
// with `ESCAPE '\'` in the SQL (Review Focus 5).
func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// Search finds links whose url/title/host/tags contain k (LIKE, escaped).
// Ordering is freq-first per §5.3. limit<=0 means no limit.
func (s *Store) Search(k, tag string, limit int) ([]model.LinkWithTags, error) {
	pattern := "%" + escapeLike(k) + "%"
	where := ` WHERE (l.url LIKE ? ESCAPE '\'
	   OR l.title LIKE ? ESCAPE '\'
	   OR l.host LIKE ? ESCAPE '\'
	   OR EXISTS (SELECT 1 FROM link_tags lt2 JOIN tags t2 ON t2.id = lt2.tag_id
	              WHERE lt2.link_id = l.id AND t2.name LIKE ? ESCAPE '\'))`
	args := []any{pattern, pattern, pattern, pattern}
	if tag != "" {
		where += ` AND l.id IN (SELECT lt3.link_id FROM link_tags lt3 JOIN tags t3 ON t3.id = lt3.tag_id WHERE t3.name = ?)`
		args = append(args, tag)
	}
	return s.queryLinks(where, args, `l.freq DESC, l.last_accessed_at DESC, l.created_at DESC`, limit)
}

// Get returns a single link by id, or a clear error if it does not exist.
func (s *Store) Get(id int64) (model.LinkWithTags, error) {
	out, err := s.queryLinks(` WHERE l.id = ?`, []any{id}, `l.id`, 1)
	if err != nil {
		return model.LinkWithTags{}, err
	}
	if len(out) == 0 {
		return model.LinkWithTags{}, fmt.Errorf("链接不存在: %d", id)
	}
	return out[0], nil
}

// Open bumps freq and refreshes last_accessed_at for a link id.
func (s *Store) Open(id int64) error {
	res, err := s.db.Exec(`UPDATE links SET freq = freq + 1, last_accessed_at = datetime('now') WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("链接不存在: %d", id)
	}
	return nil
}

// Stats returns link/tag/extraction counts and the top-5 by freq.
func (s *Store) Stats() (model.Stats, error) {
	var st model.Stats
	if err := s.db.QueryRow(`SELECT count(*) FROM links`).Scan(&st.Links); err != nil {
		return st, err
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM tags`).Scan(&st.Tags); err != nil {
		return st, err
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM extractions`).Scan(&st.Extractions); err != nil {
		return st, err
	}
	top, err := s.queryLinks("", nil, `l.freq DESC, l.last_accessed_at DESC, l.created_at DESC`, 5)
	if err != nil {
		return st, err
	}
	for _, lw := range top {
		st.Top = append(st.Top, lw.Link)
	}
	return st, nil
}

// Delete removes links by id (cascade deletes link_tags; orphan tags are

// scanLink scans one row of the List query into a LinkWithTags.
func scanLink(r interface{ Scan(...any) error }) (model.LinkWithTags, error) {
	var l model.Link
	var rawURL, scheme, host, title, note, lastAccessed sql.NullString
	var port sql.NullInt64
	var tags string
	err := r.Scan(&l.ID, &l.URL, &rawURL, &scheme, &host, &port, &title, &note,
		&l.Freq, &l.SeenCount, &l.Origin, &l.FirstSeenAt, &l.LastSeenAt, &lastAccessed,
		&l.CreatedAt, &l.UpdatedAt, &tags)
	if err != nil {
		return model.LinkWithTags{}, err
	}
	l.RawURL = rawURL.String
	l.Scheme = scheme.String
	l.Host = host.String
	l.Title = title.String
	l.Note = note.String
	l.LastAccessedAt = lastAccessed.String
	if port.Valid {
		p := int(port.Int64)
		l.Port = &p
	}
	lw := model.LinkWithTags{Link: l}
	if tags != "" {
		parts := strings.Split(tags, ",")
		sort.Strings(parts)
		lw.Tags = parts
	}
	return lw, nil
}

// Delete removes links by id (cascade deletes link_tags; orphan tags are
// cleaned by the trigger). Returns the number of rows removed.
func (s *Store) Delete(ids []int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	res, err := s.db.Exec(`DELETE FROM links WHERE id IN (`+ph+`)`, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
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

// Extractions returns every audit row, oldest first.
func (s *Store) Extractions() ([]model.Extraction, error) {
	rows, err := s.db.Query(`SELECT source, mode, input_len, link_count FROM extractions ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list extractions: %w", err)
	}
	defer rows.Close()
	var out []model.Extraction
	for rows.Next() {
		var e model.Extraction
		if err := rows.Scan(&e.Source, &e.Mode, &e.InputLen, &e.LinkCount); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// GetMeta reads one meta key; an absent key returns ("", nil).
func (s *Store) GetMeta(key string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	if err == nil {
		return v, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return "", fmt.Errorf("get meta %q: %w", key, err)
}

// SetMeta upserts one meta key.
func (s *Store) SetMeta(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO meta (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	if err != nil {
		return fmt.Errorf("set meta %q: %w", key, err)
	}
	return nil
}
