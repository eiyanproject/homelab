// Package store is the panel's SQLite database: settings and their history,
// API keys (hashed), the audit log, the owner's login and the OMV share's
// address and login (the database is 0600, like the video editor's
// settings.json; the password is never returned by the API).
package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"

	"github.com/eiyanproject/homelab/services/panel/internal/auth"
	"github.com/eiyanproject/homelab/services/panel/internal/settings"
	"github.com/eiyanproject/homelab/services/panel/internal/share"
)

const schema = `
CREATE TABLE IF NOT EXISTS settings (
  id    INTEGER PRIMARY KEY AUTOINCREMENT,
  json  TEXT NOT NULL,
  actor TEXT NOT NULL,
  at    TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS api_keys (
  name      TEXT PRIMARY KEY,
  hash      TEXT NOT NULL UNIQUE,
  actions   TEXT NOT NULL,
  enabled   INTEGER NOT NULL DEFAULT 1,
  created   TEXT NOT NULL,
  last_used TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS audit (
  id     INTEGER PRIMARY KEY AUTOINCREMENT,
  at     TEXT NOT NULL,
  actor  TEXT NOT NULL,
  action TEXT NOT NULL,
  detail TEXT NOT NULL,
  ip     TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS audit_at ON audit(at);
CREATE TABLE IF NOT EXISTS owner (
  id        INTEGER PRIMARY KEY CHECK (id = 1),
  name      TEXT NOT NULL,
  pw_hash   TEXT NOT NULL,
  totp      TEXT NOT NULL,
  last_step INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS share (
  id         INTEGER PRIMARY KEY CHECK (id = 1),
  address    TEXT NOT NULL,
  username   TEXT NOT NULL,
  password   TEXT NOT NULL,
  domain     TEXT NOT NULL,
  options    TEXT NOT NULL,
  auto_mount INTEGER NOT NULL
);`

// Store is safe for concurrent use.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// Key is an API key as listed; the token itself is never stored.
type Key struct {
	Name     string
	Actions  []string
	Enabled  bool
	Created  time.Time
	LastUsed time.Time
}

// AuditRow is one audited action.
type AuditRow struct {
	At                        time.Time
	Actor, Action, Detail, IP string
}

// Owner is the one login.
type Owner struct {
	Name, PasswordHash, TOTPSecret string
}

// ErrNoKey is returned for an unknown or disabled key.
var ErrNoKey = errors.New("no such key")

// Open opens (or creates) the database. created is true when the file did
// not exist: only then are the default settings seeded, so later runs of the
// install never undo what the owner set.
func Open(path string) (*Store, bool, error) {
	_, statErr := os.Stat(path)
	created := errors.Is(statErr, os.ErrNotExist)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, false, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, false, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, false, err
	}
	s := &Store{db: db, now: time.Now}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM settings`).Scan(&n); err != nil {
		_ = db.Close()
		return nil, false, err
	}
	if created || n == 0 {
		if err := s.PutSettings(settings.Defaults(), "install"); err != nil {
			_ = db.Close()
			return nil, false, err
		}
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = db.Close()
		return nil, false, err
	}
	return s, created, nil
}

// SetClock replaces the time source (tests).
func (s *Store) SetClock(f func() time.Time) { s.now = f }

func (s *Store) Close() error { return s.db.Close() }

// Ping reports whether the database answers (readiness).
func (s *Store) Ping() error { return s.db.Ping() }

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func parseTS(v string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, v)
	return t
}

// Settings returns the current settings.
func (s *Store) Settings() (settings.Settings, error) {
	var raw string
	if err := s.db.QueryRow(`SELECT json FROM settings ORDER BY id DESC LIMIT 1`).Scan(&raw); err != nil {
		return settings.Settings{}, err
	}
	var out settings.Settings
	err := json.Unmarshal([]byte(raw), &out)
	return out, err
}

// PutSettings records n as the current settings; earlier versions stay as history.
func (s *Store) PutSettings(n settings.Settings, actor string) error {
	raw, err := json.Marshal(n)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO settings(json, actor, at) VALUES(?,?,?)`, string(raw), actor, ts(s.now()))
	return err
}

// Share returns the OMV share as set up; a zero Config when it never was.
func (s *Store) Share() (share.Config, error) {
	var c share.Config
	var auto int
	err := s.db.QueryRow(`SELECT address, username, password, domain, options, auto_mount FROM share WHERE id = 1`).
		Scan(&c.Address, &c.Username, &c.Password, &c.Domain, &c.Options, &auto)
	if errors.Is(err, sql.ErrNoRows) {
		return share.Config{}, nil
	}
	c.AutoMount = auto == 1
	return c, err
}

// PutShare stores the share. An empty password keeps the stored one unless
// clearPassword is set (as in the video editor: the password is write-only).
func (s *Store) PutShare(c share.Config, clearPassword bool) error {
	if c.Password == "" && !clearPassword {
		cur, err := s.Share()
		if err != nil {
			return err
		}
		c.Password = cur.Password
	}
	auto := 0
	if c.AutoMount {
		auto = 1
	}
	_, err := s.db.Exec(`INSERT INTO share(id, address, username, password, domain, options, auto_mount) VALUES(1,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET address=excluded.address, username=excluded.username, password=excluded.password,
		domain=excluded.domain, options=excluded.options, auto_mount=excluded.auto_mount`,
		c.Address, c.Username, c.Password, c.Domain, c.Options, auto)
	return err
}

func hashKey(plain string) string {
	h := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(h[:])
}

// CreateKey makes a key and returns its token once. Only the hash is kept.
func (s *Store) CreateKey(name string, actions []string) (string, error) {
	if name == "" {
		return "", errors.New("key name is empty")
	}
	plain := "pk_" + auth.RandToken(32)
	acts, _ := json.Marshal(actions)
	_, err := s.db.Exec(`INSERT INTO api_keys(name, hash, actions, created) VALUES(?,?,?,?)`,
		name, hashKey(plain), string(acts), ts(s.now()))
	if err != nil {
		return "", err
	}
	return plain, nil
}

// Keys lists every key, enabled or not.
func (s *Store) Keys() ([]Key, error) {
	rows, err := s.db.Query(`SELECT name, actions, enabled, created, last_used FROM api_keys ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Key
	for rows.Next() {
		var k Key
		var acts, created, used string
		var en int
		if err := rows.Scan(&k.Name, &acts, &en, &created, &used); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(acts), &k.Actions)
		k.Enabled, k.Created, k.LastUsed = en == 1, parseTS(created), parseTS(used)
		out = append(out, k)
	}
	return out, rows.Err()
}

// KeyByToken finds an enabled key by its token and records its use.
// An unknown or disabled key returns ErrNoKey.
func (s *Store) KeyByToken(plain string) (Key, error) {
	var k Key
	var acts, created string
	err := s.db.QueryRow(`SELECT name, actions, created FROM api_keys WHERE hash = ? AND enabled = 1`,
		hashKey(plain)).Scan(&k.Name, &acts, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return Key{}, ErrNoKey
	}
	if err != nil {
		return Key{}, err
	}
	_ = json.Unmarshal([]byte(acts), &k.Actions)
	k.Enabled, k.Created, k.LastUsed = true, parseTS(created), s.now()
	_, err = s.db.Exec(`UPDATE api_keys SET last_used = ? WHERE name = ?`, ts(k.LastUsed), k.Name)
	return k, err
}

// SetKeyEnabled turns a key on or off (the off switch for Command Center).
func (s *Store) SetKeyEnabled(name string, on bool) error {
	v := 0
	if on {
		v = 1
	}
	res, err := s.db.Exec(`UPDATE api_keys SET enabled = ? WHERE name = ?`, v, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNoKey
	}
	return nil
}

// DeleteKey removes a key for good.
func (s *Store) DeleteKey(name string) error {
	res, err := s.db.Exec(`DELETE FROM api_keys WHERE name = ?`, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNoKey
	}
	return nil
}

// Audit records who did what.
func (s *Store) Audit(actor, action, detail, ip string) error {
	_, err := s.db.Exec(`INSERT INTO audit(at, actor, action, detail, ip) VALUES(?,?,?,?,?)`,
		ts(s.now()), actor, action, detail, ip)
	return err
}

// AuditSince returns audit rows from t on, newest first.
func (s *Store) AuditSince(t time.Time) ([]AuditRow, error) {
	rows, err := s.db.Query(`SELECT at, actor, action, detail, ip FROM audit WHERE at >= ? ORDER BY id DESC`, ts(t))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []AuditRow
	for rows.Next() {
		var r AuditRow
		var at string
		if err := rows.Scan(&at, &r.Actor, &r.Action, &r.Detail, &r.IP); err != nil {
			return nil, err
		}
		r.At = parseTS(at)
		out = append(out, r)
	}
	return out, rows.Err()
}

// PruneAudit deletes audit rows older than d.
func (s *Store) PruneAudit(d time.Duration) error {
	_, err := s.db.Exec(`DELETE FROM audit WHERE at < ?`, ts(s.now().Add(-d)))
	return err
}

// Owner returns the login, ok=false before adduser has run.
func (s *Store) Owner() (Owner, bool, error) {
	var o Owner
	err := s.db.QueryRow(`SELECT name, pw_hash, totp FROM owner WHERE id = 1`).Scan(&o.Name, &o.PasswordHash, &o.TOTPSecret)
	if errors.Is(err, sql.ErrNoRows) {
		return Owner{}, false, nil
	}
	return o, err == nil, err
}

// SetOwner creates or replaces the login and resets the TOTP replay guard.
func (s *Store) SetOwner(o Owner) error {
	_, err := s.db.Exec(`INSERT INTO owner(id, name, pw_hash, totp, last_step) VALUES(1,?,?,?,0)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, pw_hash=excluded.pw_hash, totp=excluded.totp, last_step=0`,
		o.Name, o.PasswordHash, o.TOTPSecret)
	return err
}

// UseTOTPStep accepts a TOTP step only once: false when step is not newer
// than the last one used (a replayed code).
func (s *Store) UseTOTPStep(step int64) (bool, error) {
	res, err := s.db.Exec(`UPDATE owner SET last_step = ? WHERE id = 1 AND last_step < ?`, step, step)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}
