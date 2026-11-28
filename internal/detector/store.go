package detector

import (
	"database/sql"
	"encoding/json"
	"fmt"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
	"strings"
)

type Store struct{ db *sql.DB }

func OpenStore(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA journal_mode=WAL; PRAGMA busy_timeout=5000;
CREATE TABLE IF NOT EXISTS schema_version(version INTEGER NOT NULL); INSERT INTO schema_version SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM schema_version);
CREATE TABLE IF NOT EXISTS runs(id TEXT PRIMARY KEY, source_id TEXT NOT NULL, model TEXT NOT NULL,status TEXT NOT NULL,created_at TEXT NOT NULL,body BLOB NOT NULL);
CREATE INDEX IF NOT EXISTS run_history ON runs(source_id,model,created_at DESC);
CREATE TABLE IF NOT EXISTS schedules(id TEXT PRIMARY KEY,body BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS events(id INTEGER PRIMARY KEY,created_at TEXT NOT NULL,kind TEXT NOT NULL,message TEXT NOT NULL);`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db}, nil
}
func (s *Store) Close() error { return s.db.Close() }
func (s *Store) SaveRun(r Run) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO runs VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET status=excluded.status,body=excluded.body`, r.ID, r.Source.ID, r.Config.Model, r.Status, r.CreatedAt.UTC().Format("2006-01-02T15:04:05.000000000Z"), b)
	return err
}
func (s *Store) Run(id string) (Run, error) {
	var b []byte
	var r Run
	err := s.db.QueryRow("SELECT body FROM runs WHERE id=?", id).Scan(&b)
	if err != nil {
		return r, err
	}
	err = json.Unmarshal(b, &r)
	return r, err
}
func (s *Store) Runs(source, model string, limit int) ([]Run, error) {
	return s.RunsPage(source, model, limit, 0)
}
func (s *Store) RunsPage(source, model string, limit, offset int) ([]Run, error) {
	if offset < 0 {
		return nil, fmt.Errorf("invalid history offset")
	}
	if limit < 1 || limit > 200 {
		limit = 50
	}
	where := []string{"1=1"}
	args := []any{}
	if source != "" {
		where = append(where, "source_id=?")
		args = append(args, source)
	}
	if model != "" {
		where = append(where, "model=?")
		args = append(args, model)
	}
	args = append(args, limit, offset)
	return s.queryRuns("SELECT body FROM runs WHERE "+strings.Join(where, " AND ")+" ORDER BY created_at DESC,rowid DESC LIMIT ? OFFSET ?", args...)
}
func (s *Store) ActiveRuns() ([]Run, error) {
	return s.queryRuns("SELECT body FROM runs WHERE status IN ('queued','prescreen','waiting','sampling','scoring') ORDER BY created_at")
}
func (s *Store) queryRuns(q string, args ...any) ([]Run, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var b []byte
		var r Run
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &r); err != nil {
			return nil, fmt.Errorf("corrupt run record: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
