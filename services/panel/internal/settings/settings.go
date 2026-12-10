// Package settings holds the platform box's own settings, their defaults and
// the rules that keep them valid. The panel stores them; nothing else edits them.
package settings

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"

	"filippo.io/age"
)

// Settings is everything the owner can change on the box.
type Settings struct {
	EventDays         int      `json:"event_days"`          // GlitchTip keeps events this many days
	BackupsKept       int      `json:"backups_kept"`        // encrypted backups kept on OMV
	BackupTime        string   `json:"backup_time"`         // HH:MM, local time
	CleanupTime       string   `json:"cleanup_time"`        // HH:MM, CI image clean-up
	CleanupUnusedDays int      `json:"cleanup_unused_days"` // CI images unused this long are removed
	AgeRecipient      string   `json:"age_recipient"`       // public key backups are encrypted to; empty = backups refused
	BackupDir         string   `json:"backup_dir"`          // under /mnt/omv
	UploadsDir        string   `json:"uploads_dir"`         // under /mnt/omv
	Repos             []string `json:"repos"`               // owner/name, one runner each
	JobMemoryMiB      int      `json:"job_memory_mib"`      // per CI job container
	JobCPUs           int      `json:"job_cpus"`            // per CI job container
	GuardUpperGB      float64  `json:"guard_upper_gb"`      // under this much free: pause CI, clean up
	GuardLowerGB      float64  `json:"guard_lower_gb"`      // under this much free: also stop running jobs
}

// OMVRoot is where the OMV share is bound into the box.
const OMVRoot = "/mnt/omv"

// Defaults are the values a new box starts with (design: "Calls made").
func Defaults() Settings {
	return Settings{
		EventDays:         30,
		BackupsKept:       14,
		BackupTime:        "02:30",
		CleanupTime:       "03:30",
		CleanupUnusedDays: 3,
		AgeRecipient:      "",
		BackupDir:         OMVRoot + "/backups",
		UploadsDir:        OMVRoot + "/glitchtip/uploads",
		Repos:             []string{"eiyanproject/homelab"},
		JobMemoryMiB:      2048,
		JobCPUs:           3,
		GuardUpperGB:      2.5,
		GuardLowerGB:      1.5,
	}
}

// FieldError names the first setting that is not allowed, and why.
type FieldError struct {
	Field   string
	Message string
}

func (e *FieldError) Error() string { return e.Field + ": " + e.Message }

var (
	timeRe = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	repoRe = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)
)

func intRange(field string, v, lo, hi int) error {
	if v < lo || v > hi {
		return &FieldError{field, fmt.Sprintf("must be between %d and %d", lo, hi)}
	}
	return nil
}

// ShareDir turns a folder as the owner sees it on the share into the path in
// the box. With the share //nas/HDD3 mounted at /mnt/omv, these are all
// /mnt/omv/server/backups: "server/backups", "/server/backups",
// "/HDD3/server/backups", `\\nas\HDD3\server\backups` and
// "/mnt/omv/server/backups". sharePath is the address after the host
// ("HDD3", or "HDD3/sub" when a subfolder is mounted).
func ShareDir(in, sharePath string) string {
	p := strings.TrimSpace(strings.ReplaceAll(in, `\`, "/"))
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, "//") { // the whole \\host\share\... address: drop the host
		p = strings.TrimPrefix(p, "//")
		if i := strings.Index(p, "/"); i >= 0 {
			p = p[i:]
		} else {
			p = ""
		}
	}
	if p == OMVRoot || strings.HasPrefix(p, OMVRoot+"/") {
		return path.Clean(p)
	}
	p = strings.TrimLeft(p, "/")
	if sp := strings.Trim(sharePath, "/"); sp != "" {
		if strings.EqualFold(p, sp) {
			p = ""
		} else if len(p) > len(sp) && strings.EqualFold(p[:len(sp)+1], sp+"/") {
			p = p[len(sp)+1:]
		}
	}
	return path.Join(OMVRoot, p)
}

// OnShare is the other way: the path in the box as a folder on the share.
func OnShare(dir string) string {
	return strings.TrimPrefix(strings.TrimPrefix(path.Clean(dir), OMVRoot), "/")
}

func omvDir(field, dir string) error {
	if strings.Contains(dir, "..") {
		return &FieldError{field, "must not contain .."}
	}
	if !strings.HasPrefix(path.Clean(dir), OMVRoot+"/") {
		return &FieldError{field, "must be a folder on the share, e.g. server/backups (not the share itself)"}
	}
	return nil
}

// Validate returns a *FieldError for the first value out of bounds, or nil.
func (s Settings) Validate() error {
	checks := []func() error{
		func() error { return intRange("event_days", s.EventDays, 1, 90) },
		func() error { return intRange("backups_kept", s.BackupsKept, 1, 60) },
		func() error { return intRange("cleanup_unused_days", s.CleanupUnusedDays, 1, 30) },
		func() error { return intRange("job_memory_mib", s.JobMemoryMiB, 512, 2560) },
		func() error { return intRange("job_cpus", s.JobCPUs, 1, 4) },
		func() error {
			if !timeRe.MatchString(s.BackupTime) {
				return &FieldError{"backup_time", "must be HH:MM (24 h)"}
			}
			return nil
		},
		func() error {
			if !timeRe.MatchString(s.CleanupTime) {
				return &FieldError{"cleanup_time", "must be HH:MM (24 h)"}
			}
			return nil
		},
		func() error {
			if s.GuardUpperGB < 0.5 || s.GuardUpperGB > 5 {
				return &FieldError{"guard_upper_gb", "must be between 0.5 and 5"}
			}
			return nil
		},
		func() error {
			if s.GuardLowerGB < 0.5 || s.GuardLowerGB > 5 {
				return &FieldError{"guard_lower_gb", "must be between 0.5 and 5"}
			}
			if s.GuardLowerGB >= s.GuardUpperGB {
				return &FieldError{"guard_lower_gb", "must be below guard_upper_gb"}
			}
			return nil
		},
		func() error { return omvDir("backup_dir", s.BackupDir) },
		func() error { return omvDir("uploads_dir", s.UploadsDir) },
		func() error {
			seen := map[string]bool{}
			for _, r := range s.Repos {
				if !repoRe.MatchString(r) {
					return &FieldError{"repos", fmt.Sprintf("%q is not owner/name", r)}
				}
				if seen[r] {
					return &FieldError{"repos", fmt.Sprintf("%q is listed twice", r)}
				}
				seen[r] = true
			}
			return nil
		},
		func() error {
			if s.AgeRecipient == "" {
				return nil
			}
			if _, err := age.ParseX25519Recipient(s.AgeRecipient); err != nil {
				return &FieldError{"age_recipient", "is not an age public key (age1...)"}
			}
			return nil
		},
	}
	for _, c := range checks {
		if err := c(); err != nil {
			return err
		}
	}
	return nil
}

// Merge applies a JSON patch to cur: fields in the patch replace, absent fields
// keep their current value, unknown fields are refused. The result is not
// validated here; callers validate the whole.
func Merge(cur Settings, patch json.RawMessage) (Settings, error) {
	next := cur
	next.Repos = append([]string(nil), cur.Repos...)
	dec := json.NewDecoder(bytes.NewReader(patch))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&next); err != nil {
		return cur, &FieldError{"body", strings.TrimPrefix(err.Error(), "json: ")}
	}
	if dec.More() {
		return cur, &FieldError{"body", "must be one JSON object"}
	}
	return next, nil
}
