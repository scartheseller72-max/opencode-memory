// Package store provides the persistent memory layer for OpenCode Desktop.
//
// It mirrors the persistence patterns used by the desktop app itself
// (drafts.sqlite: WAL journal mode, key/value documents, blobs) and adds a
// memory model with full-text search (FTS5) and recall ranking.
package store

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS memory (
  id               TEXT PRIMARY KEY,
  kind             TEXT NOT NULL DEFAULT 'note',
  project          TEXT,
  session          TEXT,
  title            TEXT NOT NULL DEFAULT '',
  content          TEXT NOT NULL,
  importance       INTEGER NOT NULL DEFAULT 2 CHECK (importance BETWEEN 0 AND 5),
  created_at       INTEGER NOT NULL,
  updated_at       INTEGER NOT NULL,
  last_recalled_at INTEGER,
  metadata         TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS idx_memory_project ON memory (project);
CREATE INDEX IF NOT EXISTS idx_memory_kind ON memory (kind);
CREATE INDEX IF NOT EXISTS idx_memory_updated ON memory (updated_at);
CREATE INDEX IF NOT EXISTS idx_memory_recalled ON memory (last_recalled_at);

CREATE TABLE IF NOT EXISTS kv (
  key        TEXT PRIMARY KEY,
  value      TEXT NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS blob (
  id         TEXT PRIMARY KEY,
  data       BLOB NOT NULL,
  created_at INTEGER NOT NULL
);

CREATE VIRTUAL TABLE IF NOT EXISTS memory_fts USING fts5(
  content,
  title,
  content='memory',
  content_rowid='rowid'
);
CREATE TRIGGER IF NOT EXISTS memory_ai AFTER INSERT ON memory BEGIN
  INSERT INTO memory_fts (rowid, content, title) VALUES (new.rowid, new.content, new.title);
END;
CREATE TRIGGER IF NOT EXISTS memory_ad AFTER DELETE ON memory BEGIN
  INSERT INTO memory_fts (memory_fts, rowid, content, title) VALUES ('delete', old.rowid, old.content, old.title);
END;
CREATE TRIGGER IF NOT EXISTS memory_au AFTER UPDATE ON memory BEGIN
  INSERT INTO memory_fts (memory_fts, rowid, content, title) VALUES ('delete', old.rowid, old.content, old.title);
  INSERT INTO memory_fts (rowid, content, title) VALUES (new.rowid, new.content, new.title);
END;
`

// Memory is one persistent memory record.
type Memory struct {
	ID             string         `json:"id"`
	Kind           string         `json:"kind"`
	Project        string         `json:"project,omitempty"`
	Session        string         `json:"session,omitempty"`
	Title          string         `json:"title"`
	Content        string         `json:"content"`
	Importance     int            `json:"importance"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
	LastRecalledAt *time.Time     `json:"last_recalled_at,omitempty"`
	Metadata       map[string]any `json:"metadata,omitempty"`
}

// NewMemory is the payload accepted when creating a memory.
type NewMemory struct {
	Kind       string         `json:"kind"`
	Project    string         `json:"project"`
	Session    string         `json:"session"`
	Title      string         `json:"title"`
	Content    string         `json:"content"`
	Importance int            `json:"importance"`
	Metadata   map[string]any `json:"metadata"`
}

// UpdateMemory is the payload accepted when patching a memory.
type UpdateMemory struct {
	Kind       *string         `json:"kind"`
	Project    *string         `json:"project"`
	Session    *string         `json:"session"`
	Title      *string         `json:"title"`
	Content    *string         `json:"content"`
	Importance *int            `json:"importance"`
	Metadata   *map[string]any `json:"metadata"`
}

// ListOptions filters a memory listing.
type ListOptions struct {
	Project string
	Session string
	Kind    string
	Query   string
	Limit   int
	Offset  int
}

// Stats describes the contents of the memory store.
type Stats struct {
	Memories    int            `json:"memories"`
	ByKind      map[string]int `json:"by_kind"`
	Projects    []string       `json:"projects"`
	TotalChars  int64          `json:"total_chars"`
	KvEntries   int            `json:"kv_entries"`
	BlobCount   int            `json:"blob_count"`
	Oldest      *time.Time     `json:"oldest,omitempty"`
	Newest      *time.Time     `json:"newest,omitempty"`
	Unrecalled  int            `json:"unrecalled"`
	DBPath      string         `json:"db_path"`
	DBSizeBytes int64          `json:"db_size_bytes"`
}

// Store is the persistent memory store backed by a single SQLite file.
type Store struct {
	db   *sql.DB
	path string
}

// Open opens (creating if needed) the memory database at path.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create db directory: %w", err)
	}
	dsn := "file:" + filepath.ToSlash(path) +
		"?_pragma=journal_mode(WAL)" +
		"&_pragma=synchronous(NORMAL)" +
		"&_pragma=busy_timeout(5000)" +
		"&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	db.SetMaxOpenConns(1) // single writer; SQLite WAL prefers serialized access
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate db: %w", err)
	}
	return &Store{db: db, path: path}, nil
}

// Close closes the underlying database.
func (s *Store) Close() error { return s.db.Close() }

// Path returns the database file path.
func (s *Store) Path() string { return s.path }

func nowMillis() int64 { return time.Now().UnixMilli() }

func newID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand unavailable: " + err.Error())
	}
	return hex.EncodeToString(b)
}

func timeFromMillis(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

// Create inserts a new memory and returns its id.
func (s *Store) Create(n NewMemory) (Memory, error) {
	if strings.TrimSpace(n.Content) == "" {
		return Memory{}, fmt.Errorf("content is required")
	}
	if n.Kind == "" {
		n.Kind = "note"
	}
	if n.Importance < 0 || n.Importance > 5 {
		n.Importance = 2
	}
	meta, err := json.Marshal(n.Metadata)
	if err != nil {
		return Memory{}, fmt.Errorf("metadata: %w", err)
	}
	id := newID()
	now := nowMillis()
	_, err = s.db.Exec(
		`INSERT INTO memory (id, kind, project, session, title, content, importance, created_at, updated_at, metadata)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, n.Kind, n.Project, n.Session, n.Title, n.Content, n.Importance, now, now, string(meta),
	)
	if err != nil {
		return Memory{}, err
	}
	return s.Get(id)
}

// Get returns a memory by id.
func (s *Store) Get(id string) (Memory, error) {
	row := s.db.QueryRow(
		`SELECT id, kind, project, session, title, content, importance,
		        created_at, updated_at, last_recalled_at, metadata
		 FROM memory WHERE id = ?`, id)
	return scanMemory(row)
}

// Update patches fields of an existing memory.
func (s *Store) Update(id string, u UpdateMemory) (Memory, error) {
	cur, err := s.Get(id)
	if err != nil {
		return Memory{}, err
	}
	if u.Kind != nil {
		cur.Kind = *u.Kind
	}
	if u.Project != nil {
		cur.Project = *u.Project
	}
	if u.Session != nil {
		cur.Session = *u.Session
	}
	if u.Title != nil {
		cur.Title = *u.Title
	}
	if u.Content != nil {
		if strings.TrimSpace(*u.Content) == "" {
			return Memory{}, fmt.Errorf("content is required")
		}
		cur.Content = *u.Content
	}
	if u.Importance != nil {
		if *u.Importance < 0 || *u.Importance > 5 {
			return Memory{}, fmt.Errorf("importance must be between 0 and 5")
		}
		cur.Importance = *u.Importance
	}
	if u.Metadata != nil {
		cur.Metadata = *u.Metadata
	}
	meta, err := json.Marshal(cur.Metadata)
	if err != nil {
		return Memory{}, fmt.Errorf("metadata: %w", err)
	}
	_, err = s.db.Exec(
		`UPDATE memory SET kind=?, project=?, session=?, title=?, content=?, importance=?, updated_at=?, metadata=?
		 WHERE id=?`,
		cur.Kind, cur.Project, cur.Session, cur.Title, cur.Content, cur.Importance, nowMillis(), string(meta), id,
	)
	if err != nil {
		return Memory{}, err
	}
	return s.Get(id)
}

// Delete removes a memory by id.
func (s *Store) Delete(id string) error {
	res, err := s.db.Exec(`DELETE FROM memory WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("memory %q not found", id)
	}
	return nil
}

// Touch marks a memory as recalled right now (updates last_recalled_at).
func (s *Store) Touch(id string) error {
	_, err := s.db.Exec(`UPDATE memory SET last_recalled_at = ? WHERE id = ?`, nowMillis(), id)
	return err
}

// List returns memories filtered by opts, ordered newest first.
// When opts.Query is set, only FTS5 matches are returned (exact search).
func (s *Store) List(opts ListOptions) ([]Memory, error) {
	where := []string{"1=1"}
	args := []any{}
	if opts.Project != "" {
		where = append(where, "project = ?")
		args = append(args, opts.Project)
	}
	if opts.Session != "" {
		where = append(where, "session = ?")
		args = append(args, opts.Session)
	}
	if opts.Kind != "" {
		where = append(where, "kind = ?")
		args = append(args, opts.Kind)
	}
	if opts.Query != "" && ftsQuery(opts.Query) != `""` {
		where = append(where, "rowid IN (SELECT rowid FROM memory_fts WHERE memory_fts MATCH ?)")
		args = append(args, ftsQuery(opts.Query))
	}
	if opts.Limit <= 0 || opts.Limit > 500 {
		opts.Limit = 50
	}
	args = append(args, opts.Limit, opts.Offset)
	rows, err := s.db.Query(
		`SELECT id, kind, project, session, title, content, importance,
		        created_at, updated_at, last_recalled_at, metadata
		 FROM memory WHERE `+strings.Join(where, " AND ")+
			` ORDER BY updated_at DESC, created_at DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMemories(rows)
}

// Recall returns memories ranked for the assistant: full-text relevance first,
// then boosted by importance, recency and "forgetting" (memories not recalled
// for a long time surface again, recently-recalled ones recede).
func (s *Store) Recall(query, project string, limit, minImportance int) ([]Memory, error) {
	if limit <= 0 || limit > 500 {
		limit = 10
	}
	if query != "" && ftsQuery(query) != `""` {
		return s.recallRanked(query, project, limit, minImportance)
	}
	where := []string{"1=1"}
	args := []any{}
	if project != "" {
		where = append(where, "project = ?")
		args = append(args, project)
	}
	if minImportance > 0 {
		where = append(where, "importance >= ?")
		args = append(args, minImportance)
	}
	args = append(args, limit)
	rows, err := s.db.Query(
		`SELECT id, kind, project, session, title, content, importance,
		        created_at, updated_at, last_recalled_at, metadata
		 FROM memory WHERE `+strings.Join(where, " AND ")+`
		 ORDER BY
		   CASE WHEN last_recalled_at IS NULL THEN 1 ELSE 0 END,
		   COALESCE(last_recalled_at, 0) ASC,
		   importance DESC,
		   updated_at DESC
		 LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	mems, err := scanMemories(rows)
	if err != nil {
		return nil, err
	}
	for i := range mems {
		_ = s.Touch(mems[i].ID)
	}
	return mems, nil
}

// recallRanked scores FTS5 matches with memory-quality adjustments.
func (s *Store) recallRanked(query, project string, limit, minImportance int) ([]Memory, error) {
	now := nowMillis()
	rows, err := s.db.Query(
		`SELECT m.id, m.kind, m.project, m.session, m.title, m.content, m.importance,
		        m.created_at, m.updated_at, m.last_recalled_at, m.metadata,
		        bm25(memory_fts) AS score
		 FROM memory_fts JOIN memory m ON m.rowid = memory_fts.rowid
		 WHERE memory_fts MATCH ?
		   AND (? = '' OR m.project = ?)
		   AND (? <= 0 OR m.importance >= ?)
		 ORDER BY
		   (bm25(memory_fts)
		    - m.importance * 0.5
		    - COALESCE(MIN(1.0, (? - m.created_at) / 2592000000.0), 0.0) * 0.1
		    + COALESCE(MIN(1.0, (? - m.last_recalled_at) / 2592000000.0), 0.0)) ASC
		 LIMIT ?`,
		ftsQuery(query), project, project, minImportance, minImportance, now, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	mems, err := scanRanked(rows)
	if err != nil {
		return nil, err
	}
	for i := range mems {
		_ = s.Touch(mems[i].ID)
	}
	return mems, nil
}

// ftsQuery turns user input into a safe FTS5 MATCH expression: every
// alphanumeric token is quoted, so punctuation can never break out.
func ftsQuery(q string) string {
	fields := strings.FieldsFunc(q, func(r rune) bool {
		return r < '0' || (r > '9' && r < 'A') || (r > 'Z' && r < 'a') || r > 'z'
	})
	quoted := make([]string, 0, len(fields))
	for _, f := range fields {
		quoted = append(quoted, `"`+f+`"`)
	}
	if len(quoted) == 0 {
		return `""`
	}
	return strings.Join(quoted, " ")
}

// Projects lists all distinct project names, newest first.
func (s *Store) Projects() ([]string, error) {
	rows, err := s.db.Query(
		`SELECT project FROM memory WHERE project IS NOT NULL AND project != ''
		 GROUP BY project ORDER BY MAX(updated_at) DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Stats computes store statistics.
func (s *Store) Stats() (Stats, error) {
	st := Stats{ByKind: map[string]int{}}
	if err := s.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(LENGTH(content)), 0) FROM memory`).
		Scan(&st.Memories, &st.TotalChars); err != nil {
		return st, err
	}
	rows, err := s.db.Query(`SELECT kind, COUNT(*) FROM memory GROUP BY kind`)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return st, err
		}
		st.ByKind[k] = n
	}
	if st.Projects, err = s.Projects(); err != nil {
		return st, err
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM kv`).Scan(&st.KvEntries); err != nil {
		return st, err
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM blob`).Scan(&st.BlobCount); err != nil {
		return st, err
	}
	var minMs, maxMs sql.NullInt64
	if err := s.db.QueryRow(`SELECT MIN(created_at), MAX(created_at) FROM memory`).Scan(&minMs, &maxMs); err == nil {
		if minMs.Valid {
			t := timeFromMillis(minMs.Int64)
			st.Oldest = &t
		}
		if maxMs.Valid {
			t := timeFromMillis(maxMs.Int64)
			st.Newest = &t
		}
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM memory WHERE last_recalled_at IS NULL`).Scan(&st.Unrecalled); err != nil {
		return st, err
	}
	if info, err := os.Stat(s.path); err == nil {
		st.DBSizeBytes = info.Size()
	}
	return st, nil
}

// Prune removes memories with importance below minImportance that were last
// updated before cutoff. Returns the number of removed records.
func (s *Store) Prune(cutoff time.Time, minImportance int) (int64, error) {
	res, err := s.db.Exec(
		`DELETE FROM memory WHERE importance < ? AND updated_at < ?`,
		minImportance, cutoff.UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// KVGet reads a generic key/value entry.
func (s *Store) KVGet(key string) (string, bool, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM kv WHERE key = ?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

// KVSet writes a generic key/value entry.
func (s *Store) KVSet(key, value string) error {
	_, err := s.db.Exec(
		`INSERT INTO kv (key, value, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, nowMillis())
	return err
}

// KVDelete removes a generic key/value entry.
func (s *Store) KVDelete(key string) error {
	_, err := s.db.Exec(`DELETE FROM kv WHERE key = ?`, key)
	return err
}

// KVKeys lists all kv keys.
func (s *Store) KVKeys() ([]string, error) {
	rows, err := s.db.Query(`SELECT key FROM kv ORDER BY key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// PutBlob stores a blob and returns its sha256 id.
func (s *Store) PutBlob(data []byte) (string, error) {
	id := blobID(data)
	_, err := s.db.Exec(
		`INSERT INTO blob (id, data, created_at) VALUES (?, ?, ?) ON CONFLICT(id) DO NOTHING`,
		id, data, nowMillis())
	if err != nil {
		return "", err
	}
	return id, nil
}

// GetBlob reads a blob by id.
func (s *Store) GetBlob(id string) ([]byte, bool, error) {
	var data []byte
	err := s.db.QueryRow(`SELECT data FROM blob WHERE id = ?`, id).Scan(&data)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

func blobID(data []byte) string {
	// sha256 of content, hex — matches the desktop app's draft blob scheme.
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ExportLines serializes the whole store as NDJSON (one record per line).
// Each line is {"type":"memory"|"kv", ...payload}.
func (s *Store) ExportLines() ([]string, error) {
	mems, err := s.List(ListOptions{Limit: 100000})
	if err != nil {
		return nil, err
	}
	keys, err := s.KVKeys()
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(mems)+len(keys))
	for _, m := range mems {
		rec := map[string]any{"type": "memory", "memory": m}
		b, err := json.Marshal(rec)
		if err != nil {
			return nil, err
		}
		out = append(out, string(b))
	}
	for _, k := range keys {
		v, ok, err := s.KVGet(k)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		rec := map[string]any{"type": "kv", "key": k, "value": v}
		b, err := json.Marshal(rec)
		if err != nil {
			return nil, err
		}
		out = append(out, string(b))
	}
	return out, nil
}

// ImportReader loads NDJSON produced by ExportLines. Returns the record count.
func (s *Store) ImportReader(r io.Reader) (int, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1<<20), 8<<20)
	n := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var rec struct {
			Type   string `json:"type"`
			Memory Memory `json:"memory"`
			Key    string `json:"key"`
			Value  string `json:"value"`
		}
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			return n, fmt.Errorf("line %d: %w", n+1, err)
		}
		switch rec.Type {
		case "memory":
			if _, err := s.Create(NewMemory{
				Kind:       rec.Memory.Kind,
				Project:    rec.Memory.Project,
				Session:    rec.Memory.Session,
				Title:      rec.Memory.Title,
				Content:    rec.Memory.Content,
				Importance: rec.Memory.Importance,
				Metadata:   rec.Memory.Metadata,
			}); err != nil {
				return n, err
			}
		case "kv":
			if err := s.KVSet(rec.Key, rec.Value); err != nil {
				return n, err
			}
		default:
			return n, fmt.Errorf("line %d: unknown type %q", n+1, rec.Type)
		}
		n++
	}
	return n, sc.Err()
}

func scanMemory(row *sql.Row) (Memory, error) {
	m := Memory{Metadata: map[string]any{}}
	var project, session sql.NullString
	var createdMs, updatedMs int64
	var recalled sql.NullInt64
	var meta string
	err := row.Scan(&m.ID, &m.Kind, &project, &session, &m.Title, &m.Content,
		&m.Importance, &createdMs, &updatedMs, &recalled, &meta)
	if err != nil {
		return Memory{}, err
	}
	m.CreatedAt = timeFromMillis(createdMs)
	m.UpdatedAt = timeFromMillis(updatedMs)
	m.Project = project.String
	m.Session = session.String
	if recalled.Valid {
		t := timeFromMillis(recalled.Int64)
		m.LastRecalledAt = &t
	}
	_ = json.Unmarshal([]byte(meta), &m.Metadata)
	return m, nil
}

func scanMemories(rows *sql.Rows) ([]Memory, error) {
	out := []Memory{}
	for rows.Next() {
		m := Memory{Metadata: map[string]any{}}
		var project, session sql.NullString
		var createdMs, updatedMs int64
		var recalled sql.NullInt64
		var meta string
		if err := rows.Scan(&m.ID, &m.Kind, &project, &session, &m.Title, &m.Content,
			&m.Importance, &createdMs, &updatedMs, &recalled, &meta); err != nil {
			return nil, err
		}
		m.CreatedAt = timeFromMillis(createdMs)
		m.UpdatedAt = timeFromMillis(updatedMs)
		m.Project = project.String
		m.Session = session.String
		if recalled.Valid {
			t := timeFromMillis(recalled.Int64)
			m.LastRecalledAt = &t
		}
		_ = json.Unmarshal([]byte(meta), &m.Metadata)
		out = append(out, m)
	}
	return out, rows.Err()
}

// scanRanked is scanMemories for queries that also select a trailing score
// column (bm25) which is dropped.
func scanRanked(rows *sql.Rows) ([]Memory, error) {
	out := []Memory{}
	for rows.Next() {
		m := Memory{Metadata: map[string]any{}}
		var project, session sql.NullString
		var createdMs, updatedMs int64
		var recalled sql.NullInt64
		var meta string
		var score float64
		if err := rows.Scan(&m.ID, &m.Kind, &project, &session, &m.Title, &m.Content,
			&m.Importance, &createdMs, &updatedMs, &recalled, &meta, &score); err != nil {
			return nil, err
		}
		m.CreatedAt = timeFromMillis(createdMs)
		m.UpdatedAt = timeFromMillis(updatedMs)
		m.Project = project.String
		m.Session = session.String
		if recalled.Valid {
			t := timeFromMillis(recalled.Int64)
			m.LastRecalledAt = &t
		}
		_ = json.Unmarshal([]byte(meta), &m.Metadata)
		out = append(out, m)
	}
	return out, rows.Err()
}