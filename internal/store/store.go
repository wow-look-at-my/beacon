// Package store keeps alert state and history in SQLite, so a daemon
// restart keeps acks, silences and the record of what fired.
package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/wow-look-at-my/tray-tool/internal/alert"
	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS alerts (
	id   TEXT PRIMARY KEY,
	data TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS history (
	seq      INTEGER PRIMARY KEY AUTOINCREMENT,
	time     INTEGER NOT NULL,
	kind     TEXT NOT NULL,
	alert_id TEXT NOT NULL,
	note     TEXT NOT NULL,
	data     TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS history_alert ON history(alert_id);
CREATE TABLE IF NOT EXISTS kv (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
`

// Store is an open state database.
type Store struct{ db *sql.DB }

// Open opens or creates the database at path.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Alerts returns every stored alert.
func (s *Store) Alerts() ([]alert.Alert, error) {
	rows, err := s.db.Query(`SELECT data FROM alerts`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []alert.Alert
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var a alert.Alert
		if err := json.Unmarshal([]byte(data), &a); err != nil {
			return nil, fmt.Errorf("stored alert: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Apply records one engine event: the alert row follows the event, and the
// event goes into history.
func (s *Store) Apply(ev alert.Event) error {
	data, err := json.Marshal(ev.Alert)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if ev.Kind == alert.EvRemove {
		_, err = tx.Exec(`DELETE FROM alerts WHERE id = ?`, ev.Alert.ID)
	} else {
		_, err = tx.Exec(`INSERT INTO alerts(id, data) VALUES(?, ?) ON CONFLICT(id) DO UPDATE SET data = excluded.data`, ev.Alert.ID, string(data))
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO history(time, kind, alert_id, note, data) VALUES(?, ?, ?, ?, ?)`,
		ev.Time.UnixMilli(), string(ev.Kind), ev.Alert.ID, ev.Note, string(data)); err != nil {
		return err
	}
	return tx.Commit()
}

// History returns the newest events first. A non-empty alertID limits the
// result to that alert.
func (s *Store) History(alertID string, limit int) ([]alert.Event, error) {
	q := `SELECT time, kind, note, data FROM history`
	var args []any
	if alertID != "" {
		q += ` WHERE alert_id = ?`
		args = append(args, alertID)
	}
	q += ` ORDER BY seq DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []alert.Event
	for rows.Next() {
		var ms int64
		var kind, note, data string
		if err := rows.Scan(&ms, &kind, &note, &data); err != nil {
			return nil, err
		}
		ev := alert.Event{Kind: alert.EventKind(kind), Time: time.UnixMilli(ms), Note: note}
		if err := json.Unmarshal([]byte(data), &ev.Alert); err != nil {
			return nil, fmt.Errorf("stored event: %w", err)
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// SetTime stores a time under key. A zero time deletes the key.
func (s *Store) SetTime(key string, t time.Time) error {
	if t.IsZero() {
		_, err := s.db.Exec(`DELETE FROM kv WHERE key = ?`, key)
		return err
	}
	_, err := s.db.Exec(`INSERT INTO kv(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, t.Format(time.RFC3339Nano))
	return err
}

// Time reads a time stored with SetTime. A missing key gives the zero time.
func (s *Store) Time(key string) (time.Time, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM kv WHERE key = ?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return time.Parse(time.RFC3339Nano, v)
}
