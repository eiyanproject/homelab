package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/eiyanproject/homelab/services/panel/internal/auth"
	"github.com/eiyanproject/homelab/services/panel/internal/settings"
	"github.com/eiyanproject/homelab/services/panel/internal/share"
)

func open(t *testing.T) (*Store, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "panel.db")
	s, created, err := Open(p)
	if err != nil || !created {
		t.Fatalf("open: %v created=%v", err, created)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, p
}

func TestSeedOnlyWhenCreated(t *testing.T) {
	s, p := open(t)
	cur, err := s.Settings()
	if err != nil || cur.EventDays != settings.Defaults().EventDays {
		t.Fatalf("seed: %+v %v", cur, err)
	}
	cur.EventDays = 7
	if err := s.PutSettings(cur, "owner"); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	s2, created, err := Open(p)
	if err != nil || created {
		t.Fatalf("reopen: %v created=%v", err, created)
	}
	defer func() { _ = s2.Close() }()
	got, _ := s2.Settings()
	if got.EventDays != 7 {
		t.Fatalf("reopen reseeded: %d", got.EventDays)
	}
}

func TestKeyStoredHashed(t *testing.T) {
	s, p := open(t)
	plain, err := s.CreateKey("command-center", []string{"read", "backup_now"})
	if err != nil {
		t.Fatal(err)
	}
	db, _ := sql.Open("sqlite", p)
	defer func() { _ = db.Close() }()
	var hash string
	if err := db.QueryRow(`SELECT hash FROM api_keys`).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if hash == plain || len(hash) != 64 {
		t.Fatalf("key not hashed: %q", hash)
	}
	k, err := s.KeyByToken(plain)
	if err != nil || k.Name != "command-center" || len(k.Actions) != 2 {
		t.Fatalf("lookup: %+v %v", k, err)
	}
}

func TestDisabledKeyNotFound(t *testing.T) {
	s, _ := open(t)
	plain, _ := s.CreateKey("cc", []string{"read"})
	if err := s.SetKeyEnabled("cc", false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.KeyByToken(plain); !errors.Is(err, ErrNoKey) {
		t.Fatalf("disabled key found: %v", err)
	}
	if _, err := s.KeyByToken("pk_wrong"); !errors.Is(err, ErrNoKey) {
		t.Fatalf("unknown key: %v", err)
	}
}

func TestPruneAudit(t *testing.T) {
	s, _ := open(t)
	now := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	s.SetClock(func() time.Time { return now.Add(-200 * 24 * time.Hour) })
	_ = s.Audit("owner", "old", "", "1.2.3.4")
	s.SetClock(func() time.Time { return now })
	_ = s.Audit("owner", "new", "", "1.2.3.4")
	if err := s.PruneAudit(180 * 24 * time.Hour); err != nil {
		t.Fatal(err)
	}
	rows, _ := s.AuditSince(time.Time{})
	if len(rows) != 1 || rows[0].Action != "new" {
		t.Fatalf("prune: %+v", rows)
	}
}

// Review Focus 4: a TOTP code used twice is refused.
func TestTOTPReplayRefused(t *testing.T) {
	s, _ := open(t)
	secret, _, _ := auth.NewTOTPSecret("platform", "owner")
	_ = s.SetOwner(Owner{Name: "owner", PasswordHash: "x", TOTPSecret: secret})
	now := time.Now()
	step, ok := auth.VerifyTOTP(secret, auth.CodeAt(secret, now), now)
	if !ok {
		t.Fatal("code did not verify")
	}
	if first, _ := s.UseTOTPStep(step); !first {
		t.Fatal("first use refused")
	}
	if again, _ := s.UseTOTPStep(step); again {
		t.Fatal("replayed code accepted")
	}
}

func TestShareBlankPasswordKeepsTheStoredOne(t *testing.T) {
	s, _ := open(t)
	if c, err := s.Share(); err != nil || c.Configured() {
		t.Fatalf("fresh store: %+v %v", c, err)
	}
	if err := s.PutShare(share.Config{Address: "//h/s", Username: "u", Password: "p1", AutoMount: true}, false); err != nil {
		t.Fatal(err)
	}
	if err := s.PutShare(share.Config{Address: "//h/s2", Username: "u2"}, false); err != nil {
		t.Fatal(err)
	}
	c, _ := s.Share()
	if c.Address != "//h/s2" || c.Username != "u2" || c.Password != "p1" || c.AutoMount {
		t.Fatalf("kept: %+v", c)
	}
	if err := s.PutShare(share.Config{Address: "//h/s2"}, true); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Share(); c.Password != "" {
		t.Fatal("password not cleared")
	}
}
