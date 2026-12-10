package settings

import (
	"encoding/json"
	"errors"
	"testing"

	"filippo.io/age"
)

func TestDefaultsValid(t *testing.T) {
	if err := Defaults().Validate(); err != nil {
		t.Fatalf("defaults invalid: %v", err)
	}
}

func TestValidate(t *testing.T) {
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		edit  func(*Settings)
		field string // "" = valid
	}{
		{"events 1", func(s *Settings) { s.EventDays = 1 }, ""},
		{"events 90", func(s *Settings) { s.EventDays = 90 }, ""},
		{"events 0", func(s *Settings) { s.EventDays = 0 }, "event_days"},
		{"events 91", func(s *Settings) { s.EventDays = 91 }, "event_days"},
		{"backups 1", func(s *Settings) { s.BackupsKept = 1 }, ""},
		{"backups 60", func(s *Settings) { s.BackupsKept = 60 }, ""},
		{"backups 0", func(s *Settings) { s.BackupsKept = 0 }, "backups_kept"},
		{"backups 61", func(s *Settings) { s.BackupsKept = 61 }, "backups_kept"},
		{"cleanup days 30", func(s *Settings) { s.CleanupUnusedDays = 30 }, ""},
		{"cleanup days 31", func(s *Settings) { s.CleanupUnusedDays = 31 }, "cleanup_unused_days"},
		{"memory 512", func(s *Settings) { s.JobMemoryMiB = 512 }, ""},
		{"memory 2560", func(s *Settings) { s.JobMemoryMiB = 2560 }, ""},
		{"memory 511", func(s *Settings) { s.JobMemoryMiB = 511 }, "job_memory_mib"},
		{"memory 2561", func(s *Settings) { s.JobMemoryMiB = 2561 }, "job_memory_mib"},
		{"cpus 4", func(s *Settings) { s.JobCPUs = 4 }, ""},
		{"cpus 0", func(s *Settings) { s.JobCPUs = 0 }, "job_cpus"},
		{"cpus 5", func(s *Settings) { s.JobCPUs = 5 }, "job_cpus"},
		{"time 23:59", func(s *Settings) { s.BackupTime = "23:59" }, ""},
		{"time 24:00", func(s *Settings) { s.BackupTime = "24:00" }, "backup_time"},
		{"time 7:5", func(s *Settings) { s.BackupTime = "7:5" }, "backup_time"},
		{"cleanup time bad", func(s *Settings) { s.CleanupTime = "noon" }, "cleanup_time"},
		{"upper 5", func(s *Settings) { s.GuardUpperGB = 5 }, ""},
		{"upper 5.1", func(s *Settings) { s.GuardUpperGB = 5.1 }, "guard_upper_gb"},
		{"lower 0.5", func(s *Settings) { s.GuardLowerGB = 0.5 }, ""},
		{"lower 0.4", func(s *Settings) { s.GuardLowerGB = 0.4 }, "guard_lower_gb"},
		{"lower equals upper", func(s *Settings) { s.GuardLowerGB, s.GuardUpperGB = 2.5, 2.5 }, "guard_lower_gb"},
		{"backup dir dotdot", func(s *Settings) { s.BackupDir = "/mnt/omv/../etc" }, "backup_dir"},
		{"backup dir outside", func(s *Settings) { s.BackupDir = "/srv/x" }, "backup_dir"},
		{"backup dir root", func(s *Settings) { s.BackupDir = "/mnt/omv" }, "backup_dir"},
		{"backup dir prefix trick", func(s *Settings) { s.BackupDir = "/mnt/omvx/a" }, "backup_dir"},
		{"uploads dir outside", func(s *Settings) { s.UploadsDir = "/tmp/up" }, "uploads_dir"},
		{"repo bare", func(s *Settings) { s.Repos = []string{"homelab"} }, "repos"},
		{"repo twice", func(s *Settings) { s.Repos = []string{"a/b", "a/b"} }, "repos"},
		{"repos empty", func(s *Settings) { s.Repos = nil }, ""},
		{"age bad", func(s *Settings) { s.AgeRecipient = "age1notakey" }, "age_recipient"},
		{"age good", func(s *Settings) { s.AgeRecipient = id.Recipient().String() }, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := Defaults()
			c.edit(&s)
			err := s.Validate()
			if c.field == "" {
				if err != nil {
					t.Fatalf("want valid, got %v", err)
				}
				return
			}
			var fe *FieldError
			if !errors.As(err, &fe) || fe.Field != c.field {
				t.Fatalf("want error on %s, got %v", c.field, err)
			}
		})
	}
}

func TestMergeKeepsAbsent(t *testing.T) {
	cur := Defaults()
	next, err := Merge(cur, json.RawMessage(`{"event_days": 7}`))
	if err != nil {
		t.Fatal(err)
	}
	if next.EventDays != 7 || next.BackupsKept != cur.BackupsKept || len(next.Repos) != 1 {
		t.Fatalf("merge wrong: %+v", next)
	}
}

func TestMergeRejectsUnknown(t *testing.T) {
	_, err := Merge(Defaults(), json.RawMessage(`{"event_dayz": 7}`))
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Field != "body" {
		t.Fatalf("want body error, got %v", err)
	}
}

func TestMergeDoesNotShareRepos(t *testing.T) {
	cur := Defaults()
	next, _ := Merge(cur, json.RawMessage(`{}`))
	next.Repos[0] = "x/y"
	if cur.Repos[0] == "x/y" {
		t.Fatal("merge shares the repos slice with cur")
	}
}

func TestShareDirTakesTheFolderAsTheShareShowsIt(t *testing.T) {
	for in, want := range map[string]string{
		"server/backups":                      "/mnt/omv/server/backups",
		"/server/backups/":                    "/mnt/omv/server/backups",
		"/HDD3/server/backups":                "/mnt/omv/server/backups",
		"hdd3/server/backups":                 "/mnt/omv/server/backups",
		`\\192.168.0.100\HDD3\server\backups`: "/mnt/omv/server/backups",
		`HDD3\server\backups`:                 "/mnt/omv/server/backups",
		"/mnt/omv/server/backups":             "/mnt/omv/server/backups",
		"HDD3server/x":                        "/mnt/omv/HDD3server/x",
		"":                                    "",
	} {
		if got := ShareDir(in, "HDD3"); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	if got := ShareDir("../etc", "HDD3"); got != "/mnt/etc" {
		t.Errorf("..: %q", got) // and Validate refuses it
	}
	if OnShare("/mnt/omv/server/backups") != "server/backups" {
		t.Error("OnShare")
	}
}
