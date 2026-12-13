// Package store is the SQLite database and the files that sit beside it.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

type App struct {
	ID        int64
	Name      string
	URL       string
	Tag       string
	Blurb     string
	Icon      string
	SortOrder int
	Visible   bool
}

type Project struct {
	ID        int64
	Title     string
	Summary   string
	URL       string
	Status    string
	Year      string
	SortOrder int
	Visible   bool
}

type Photo struct {
	ID        int64
	Title     string
	Caption   string
	Alt       string
	Format    string
	Width     int
	Height    int
	ThumbW    int
	ThumbH    int
	SortOrder int
	TakenAt   string
	CreatedAt time.Time
}

type Feed struct {
	ID            int64
	Name          string
	URL           string
	SortOrder     int
	Enabled       bool
	ItemCount     int
	LastFetchedAt time.Time
	LastOKAt      time.Time
	LastError     string
}

type IncomingItem struct {
	GUID        string
	Title       string
	Link        string
	Snippet     string
	PublishedAt time.Time
}

type Item struct {
	ID          int64
	FeedID      int64
	FeedName    string
	Title       string
	Link        string
	Snippet     string
	PublishedAt time.Time
}

type Session struct {
	TokenHash string
	CSRF      string
	ExpiresAt time.Time
	PassFP    string
}

type Message struct {
	ID        int64
	Name      string
	Email     string
	Body      string
	CreatedAt time.Time
}

type Store struct {
	db       *sql.DB
	photoDir string
	iconDir  string
}

func Open(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	photoDir := filepath.Join(dataDir, "photos")
	iconDir := filepath.Join(dataDir, "icons")
	if err := os.MkdirAll(photoDir, 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(iconDir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, "bitsmith.db")
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	s := &Store{db: db, photoDir: photoDir, iconDir: iconDir}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.seed(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

func (s *Store) IconDir() string { return s.iconDir }

func (s *Store) migrate() error {
	_, err := s.db.Exec(schema)
	return err
}

const schema = `
CREATE TABLE IF NOT EXISTS apps (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  url TEXT NOT NULL,
  tag TEXT NOT NULL DEFAULT '',
  blurb TEXT NOT NULL DEFAULT '',
  icon TEXT NOT NULL DEFAULT '',
  sort_order INTEGER NOT NULL DEFAULT 0,
  visible INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS projects (
  id INTEGER PRIMARY KEY,
  title TEXT NOT NULL,
  summary TEXT NOT NULL DEFAULT '',
  url TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT '',
  year TEXT NOT NULL DEFAULT '',
  sort_order INTEGER NOT NULL DEFAULT 0,
  visible INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS photos (
  id INTEGER PRIMARY KEY,
  title TEXT NOT NULL DEFAULT '',
  caption TEXT NOT NULL DEFAULT '',
  alt TEXT NOT NULL DEFAULT '',
  format TEXT NOT NULL,
  width INTEGER NOT NULL,
  height INTEGER NOT NULL,
  thumb_w INTEGER NOT NULL,
  thumb_h INTEGER NOT NULL,
  sort_order INTEGER NOT NULL DEFAULT 0,
  taken_at TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS feeds (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  url TEXT NOT NULL,
  sort_order INTEGER NOT NULL DEFAULT 0,
  enabled INTEGER NOT NULL DEFAULT 1,
  last_fetched_at TEXT NOT NULL DEFAULT '',
  last_ok_at TEXT NOT NULL DEFAULT '',
  last_error TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS feed_items (
  id INTEGER PRIMARY KEY,
  feed_id INTEGER NOT NULL REFERENCES feeds(id) ON DELETE CASCADE,
  guid TEXT NOT NULL,
  title TEXT NOT NULL,
  link TEXT NOT NULL,
  snippet TEXT NOT NULL DEFAULT '',
  published_at TEXT NOT NULL DEFAULT '',
  UNIQUE(feed_id, guid)
);

CREATE INDEX IF NOT EXISTS idx_feed_items_published ON feed_items(published_at DESC);
CREATE INDEX IF NOT EXISTS idx_feed_items_feed ON feed_items(feed_id);

CREATE TABLE IF NOT EXISTS sessions (
  token_hash TEXT PRIMARY KEY,
  csrf TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  pass_fp TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS rate_limits (
  id INTEGER PRIMARY KEY,
  key TEXT NOT NULL,
  at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_rate_key ON rate_limits(key, at);

CREATE TABLE IF NOT EXISTS messages (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  email TEXT NOT NULL,
  body TEXT NOT NULL,
  created_at TEXT NOT NULL
);
`

func (s *Store) seed() error {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM apps`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	now := nowStamp()
	type row struct {
		name, url, tag, icon string
		sort                 int
	}
	apps := []row{
		{"Trilium Notes", "https://trilium.bitsmith.cc", "Notes", "trilium-notes", 1},
		{"Navidrome", "https://subsonic.bitsmith.cc", "Music", "navidrome", 2},
		{"Papra", "https://docs.bitsmith.cc", "Docs", "papra", 3},
		{"Immich", "https://photo.bitsmith.cc", "Photos", "immich", 4},
		{"Mealie", "https://mail.bitsmith.cc", "Recipes", "mealie", 5},
		{"Audiobook Shelf", "https://abs.bitsmith.cc", "Books & Pods", "audiobookshelf", 6},
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, a := range apps {
		if _, err := tx.Exec(`INSERT INTO apps (name, url, tag, blurb, icon, sort_order, visible, created_at, updated_at)
			VALUES (?, ?, ?, '', ?, ?, 1, ?, ?)`, a.name, a.url, a.tag, a.icon, a.sort, now, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func nowStamp() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func parseStamp(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t, err = time.Parse(time.RFC3339, s)
		if err != nil {
			return time.Time{}
		}
	}
	return t
}

type scanner interface{ Scan(...any) error }

func scanApp(row scanner) (App, error) {
	var a App
	var vis int
	err := row.Scan(&a.ID, &a.Name, &a.URL, &a.Tag, &a.Blurb, &a.Icon, &a.SortOrder, &vis)
	a.Visible = vis == 1
	return a, err
}

func (s *Store) ListApps(ctx context.Context, publicOnly bool) ([]App, error) {
	q := `SELECT id, name, url, tag, blurb, icon, sort_order, visible FROM apps`
	if publicOnly {
		q += ` WHERE visible = 1`
	}
	q += ` ORDER BY sort_order ASC, id ASC`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []App{}
	for rows.Next() {
		a, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) CreateApp(ctx context.Context, a App) (int64, error) {
	now := nowStamp()
	vis := 0
	if a.Visible {
		vis = 1
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO apps (name, url, tag, blurb, icon, sort_order, visible, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, COALESCE((SELECT MAX(sort_order) FROM apps), 0) + 1, ?, ?, ?)`,
		a.Name, a.URL, a.Tag, a.Blurb, a.Icon, vis, now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateApp(ctx context.Context, a App) error {
	vis := 0
	if a.Visible {
		vis = 1
	}
	res, err := s.db.ExecContext(ctx, `UPDATE apps SET name=?, url=?, tag=?, blurb=?, icon=?, visible=?, updated_at=? WHERE id=?`,
		a.Name, a.URL, a.Tag, a.Blurb, a.Icon, vis, nowStamp(), a.ID)
	return rowsAffected(res, err)
}

func (s *Store) DeleteApp(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM apps WHERE id=?`, id)
	return rowsAffected(res, err)
}

func scanProject(row scanner) (Project, error) {
	var p Project
	var vis int
	err := row.Scan(&p.ID, &p.Title, &p.Summary, &p.URL, &p.Status, &p.Year, &p.SortOrder, &vis)
	p.Visible = vis == 1
	return p, err
}

func (s *Store) ListProjects(ctx context.Context, publicOnly bool) ([]Project, error) {
	q := `SELECT id, title, summary, url, status, year, sort_order, visible FROM projects`
	if publicOnly {
		q += ` WHERE visible = 1`
	}
	q += ` ORDER BY sort_order ASC, id ASC`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Project{}
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) CreateProject(ctx context.Context, p Project) (int64, error) {
	now := nowStamp()
	vis := 0
	if p.Visible {
		vis = 1
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO projects (title, summary, url, status, year, sort_order, visible, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, COALESCE((SELECT MAX(sort_order) FROM projects), 0) + 1, ?, ?, ?)`,
		p.Title, p.Summary, p.URL, p.Status, p.Year, vis, now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateProject(ctx context.Context, p Project) error {
	vis := 0
	if p.Visible {
		vis = 1
	}
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET title=?, summary=?, url=?, status=?, year=?, visible=?, updated_at=? WHERE id=?`,
		p.Title, p.Summary, p.URL, p.Status, p.Year, vis, nowStamp(), p.ID)
	return rowsAffected(res, err)
}

func (s *Store) DeleteProject(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM projects WHERE id=?`, id)
	return rowsAffected(res, err)
}

func scanPhoto(row scanner) (Photo, error) {
	var p Photo
	var created string
	err := row.Scan(&p.ID, &p.Title, &p.Caption, &p.Alt, &p.Format, &p.Width, &p.Height, &p.ThumbW, &p.ThumbH, &p.SortOrder, &p.TakenAt, &created)
	p.CreatedAt = parseStamp(created)
	return p, err
}

func (s *Store) ListPhotos(ctx context.Context) ([]Photo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, title, caption, alt, format, width, height, thumb_w, thumb_h, sort_order, taken_at, created_at
		FROM photos ORDER BY sort_order ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Photo{}
	for rows.Next() {
		p, err := scanPhoto(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetPhoto(ctx context.Context, id int64) (Photo, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, title, caption, alt, format, width, height, thumb_w, thumb_h, sort_order, taken_at, created_at
		FROM photos WHERE id=?`, id)
	p, err := scanPhoto(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Photo{}, ErrNotFound
	}
	return p, err
}

func (s *Store) CreatePhoto(ctx context.Context, p Photo) (int64, error) {
	now := nowStamp()
	res, err := s.db.ExecContext(ctx, `INSERT INTO photos (title, caption, alt, format, width, height, thumb_w, thumb_h, sort_order, taken_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, COALESCE((SELECT MAX(sort_order) FROM photos), 0) + 1, ?, ?, ?)`,
		p.Title, p.Caption, p.Alt, p.Format, p.Width, p.Height, p.ThumbW, p.ThumbH, p.TakenAt, now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdatePhoto(ctx context.Context, p Photo) error {
	res, err := s.db.ExecContext(ctx, `UPDATE photos SET title=?, caption=?, alt=?, updated_at=? WHERE id=?`,
		p.Title, p.Caption, p.Alt, nowStamp(), p.ID)
	return rowsAffected(res, err)
}

func (s *Store) DeletePhoto(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM photos WHERE id=?`, id)
	if err = rowsAffected(res, err); err != nil {
		return err
	}
	matches, _ := filepath.Glob(filepath.Join(s.photoDir, strconv.FormatInt(id, 10)+".*"))
	for _, m := range matches {
		base := filepath.Base(m)
		prefix := strconv.FormatInt(id, 10) + "."
		if strings.HasPrefix(base, prefix) {
			_ = os.Remove(m)
		}
	}
	return nil
}

func (s *Store) PhotoPaths(id int64, format string) (display, thumb string) {
	ext := "jpg"
	if format == "png" {
		ext = "png"
	}
	base := strconv.FormatInt(id, 10)
	return filepath.Join(s.photoDir, base+"."+ext), filepath.Join(s.photoDir, base+".thumb."+ext)
}

func (s *Store) ListFeeds(ctx context.Context) ([]Feed, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT f.id, f.name, f.url, f.sort_order, f.enabled, f.last_fetched_at, f.last_ok_at, f.last_error,
		(SELECT COUNT(*) FROM feed_items i WHERE i.feed_id = f.id)
		FROM feeds f ORDER BY f.sort_order ASC, f.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Feed{}
	for rows.Next() {
		var f Feed
		var enabled int
		var fetched, okAt string
		if err := rows.Scan(&f.ID, &f.Name, &f.URL, &f.SortOrder, &enabled, &fetched, &okAt, &f.LastError, &f.ItemCount); err != nil {
			return nil, err
		}
		f.Enabled = enabled == 1
		f.LastFetchedAt = parseStamp(fetched)
		f.LastOKAt = parseStamp(okAt)
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) GetFeed(ctx context.Context, id int64) (Feed, error) {
	feeds, err := s.ListFeeds(ctx)
	if err != nil {
		return Feed{}, err
	}
	for _, f := range feeds {
		if f.ID == id {
			return f, nil
		}
	}
	return Feed{}, ErrNotFound
}

func (s *Store) CreateFeed(ctx context.Context, f Feed) (int64, error) {
	now := nowStamp()
	en := 0
	if f.Enabled {
		en = 1
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO feeds (name, url, sort_order, enabled, last_fetched_at, last_ok_at, last_error, created_at, updated_at)
		VALUES (?, ?, COALESCE((SELECT MAX(sort_order) FROM feeds), 0) + 1, ?, '', '', '', ?, ?)`,
		f.Name, f.URL, en, now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateFeed(ctx context.Context, f Feed, clearItems bool) error {
	en := 0
	if f.Enabled {
		en = 1
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE feeds SET name=?, url=?, enabled=?, updated_at=? WHERE id=?`,
		f.Name, f.URL, en, nowStamp(), f.ID)
	if err = rowsAffected(res, err); err != nil {
		return err
	}
	if clearItems {
		if _, err := tx.ExecContext(ctx, `DELETE FROM feed_items WHERE feed_id=?`, f.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) DeleteFeed(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM feeds WHERE id=?`, id)
	return rowsAffected(res, err)
}

// MarkFeedResult records a fetch. A non-empty errMsg keeps the old items.
// An empty errMsg upserts items and drops the oldest past 40 per feed.
func (s *Store) MarkFeedResult(ctx context.Context, id int64, errMsg string, items []IncomingItem) error {
	now := nowStamp()
	if errMsg != "" {
		_, err := s.db.ExecContext(ctx, `UPDATE feeds SET last_fetched_at=?, last_error=?, updated_at=? WHERE id=?`,
			now, errMsg, now, id)
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE feeds SET last_fetched_at=?, last_ok_at=?, last_error='', updated_at=? WHERE id=?`,
		now, now, now, id); err != nil {
		return err
	}
	for _, it := range items {
		pub := ""
		if !it.PublishedAt.IsZero() {
			pub = it.PublishedAt.UTC().Format(time.RFC3339)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO feed_items (feed_id, guid, title, link, snippet, published_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(feed_id, guid) DO UPDATE SET title=excluded.title, link=excluded.link, snippet=excluded.snippet, published_at=excluded.published_at`,
			id, it.GUID, it.Title, it.Link, it.Snippet, pub); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM feed_items WHERE feed_id=? AND id NOT IN (
		SELECT id FROM feed_items WHERE feed_id=? ORDER BY published_at DESC, id DESC LIMIT 40)`, id, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListItems(ctx context.Context, feedID int64, limit int) ([]Item, error) {
	if limit <= 0 || limit > 100 {
		limit = 60
	}
	q := `SELECT i.id, i.feed_id, f.name, i.title, i.link, i.snippet, i.published_at
		FROM feed_items i JOIN feeds f ON f.id = i.feed_id
		WHERE f.enabled = 1`
	args := []any{}
	if feedID != 0 {
		q += ` AND i.feed_id = ?`
		args = append(args, feedID)
	}
	q += ` ORDER BY i.published_at DESC, i.id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Item{}
	for rows.Next() {
		var it Item
		var pub string
		if err := rows.Scan(&it.ID, &it.FeedID, &it.FeedName, &it.Title, &it.Link, &it.Snippet, &pub); err != nil {
			return nil, err
		}
		it.PublishedAt = parseStamp(pub)
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Store) CountFeedErrors(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM feeds WHERE enabled = 1 AND last_error != ''`).Scan(&n)
	return n, err
}

func (s *Store) Move(ctx context.Context, table string, id int64, dir int) error {
	switch table {
	case "apps", "projects", "photos", "feeds":
	default:
		return fmt.Errorf("unknown table")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var sort int
	err = tx.QueryRowContext(ctx, `SELECT sort_order FROM `+table+` WHERE id=?`, id).Scan(&sort)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	q := `SELECT id, sort_order FROM ` + table + ` WHERE sort_order < ? OR (sort_order = ? AND id < ?) ORDER BY sort_order DESC, id DESC LIMIT 1`
	if dir > 0 {
		q = `SELECT id, sort_order FROM ` + table + ` WHERE sort_order > ? OR (sort_order = ? AND id > ?) ORDER BY sort_order ASC, id ASC LIMIT 1`
	}
	var nid int64
	var nsort int
	err = tx.QueryRowContext(ctx, q, sort, sort, id).Scan(&nid, &nsort)
	if errors.Is(err, sql.ErrNoRows) {
		return tx.Commit()
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET sort_order=? WHERE id=?`, -1, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET sort_order=? WHERE id=?`, sort, nid); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET sort_order=? WHERE id=?`, nsort, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) CreateSession(ctx context.Context, hash, csrf, passFP string, exp time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO sessions (token_hash, csrf, expires_at, pass_fp, created_at) VALUES (?, ?, ?, ?, ?)`,
		hash, csrf, exp.UTC().Format(time.RFC3339), passFP, nowStamp())
	return err
}

func (s *Store) GetSession(ctx context.Context, hash string) (Session, error) {
	var sess Session
	var exp string
	err := s.db.QueryRowContext(ctx, `SELECT token_hash, csrf, expires_at, pass_fp FROM sessions WHERE token_hash=?`, hash).
		Scan(&sess.TokenHash, &sess.CSRF, &exp, &sess.PassFP)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, err
	}
	sess.ExpiresAt = parseStamp(exp)
	if !sess.ExpiresAt.After(time.Now()) {
		_ = s.DeleteSession(ctx, hash)
		return Session{}, ErrNotFound
	}
	return sess, nil
}

func (s *Store) DeleteSession(ctx context.Context, hash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash=?`, hash)
	return err
}

func (s *Store) Sweep(ctx context.Context) error {
	now := time.Now().UTC().Format(time.RFC3339)
	old := time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339)
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ?`, now); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM rate_limits WHERE at < ?`, old)
	return err
}

func (s *Store) RateLimited(ctx context.Context, key string, window time.Duration, max int) (bool, error) {
	cutoff := time.Now().Add(-window).UTC().Format(time.RFC3339Nano)
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM rate_limits WHERE key=? AND at > ?`, key, cutoff).Scan(&n)
	if err != nil {
		return false, err
	}
	return n >= max, nil
}

func (s *Store) MarkAttempt(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO rate_limits (key, at) VALUES (?, ?)`, key, nowStamp())
	return err
}

func (s *Store) ClearAttempts(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM rate_limits WHERE key=?`, key)
	return err
}

func (s *Store) AddMessage(ctx context.Context, name, email, body string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO messages (name, email, body, created_at) VALUES (?, ?, ?, ?)`,
		name, email, body, nowStamp())
	return err
}

func (s *Store) ListMessages(ctx context.Context) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, email, body, created_at FROM messages ORDER BY id DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		var m Message
		var created string
		if err := rows.Scan(&m.ID, &m.Name, &m.Email, &m.Body, &created); err != nil {
			return nil, err
		}
		m.CreatedAt = parseStamp(created)
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) DeleteMessage(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM messages WHERE id=?`, id)
	return rowsAffected(res, err)
}

func rowsAffected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if res == nil {
		return nil
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
