// Package share is the OMV share, set up in the panel the way the video
// editor does it: the owner enters the SMB address and login in Settings,
// and the panel mounts it itself at /mnt/omv (the CT is privileged with
// mount=cifs for this).
//
// Report, never poll: a mount is attempted once at start (when auto-mount is
// on) and whenever the owner asks. There is no retry timer - retrying a
// sleeping NAS on a schedule spins its disks up for nothing and hides why the
// share was missing. Three states read differently: not connected yet (never
// tried), connected, and offline (tried and failed, with the mount error).
package share

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/eiyanproject/homelab/services/panel/internal/system"
)

// Config is the share as the owner set it. Password never leaves the store
// except to the mount's credentials file.
type Config struct {
	Address   string `json:"address"` // //host/share[/folder]
	Username  string `json:"username"`
	Password  string `json:"-"`
	Domain    string `json:"domain"`
	Options   string `json:"options"` // appended to mount -o
	AutoMount bool   `json:"auto_mount"`
}

// Configured is true once an address is set.
func (c Config) Configured() bool { return c.Address != "" }

// FieldError names the field that is not allowed, and why.
type FieldError struct{ Field, Message string }

func (e *FieldError) Error() string { return e.Field + ": " + e.Message }

var (
	hostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)
	// a path part: no control characters, slashes, commas or quotes
	partRe = regexp.MustCompile(`^[^\x00-\x1f/\\,"']+$`)
	userRe = regexp.MustCompile(`^[^\x00-\x1f,=]*$`)
	optsRe = regexp.MustCompile(`^[A-Za-z0-9_.=,-]*$`)
)

// NormaliseAddress turns \\host\share, //host/share or smb://host/share
// (each with optional subfolders) into //host/share/folder.
func NormaliseAddress(a string) (string, error) {
	a = strings.TrimSpace(a)
	if a == "" {
		return "", nil
	}
	a = strings.ReplaceAll(a, `\`, "/")
	a = strings.TrimPrefix(a, "smb:")
	if !strings.HasPrefix(a, "//") {
		return "", &FieldError{"address", `must look like \\host\share or //host/share`}
	}
	parts := strings.Split(strings.Trim(a[2:], "/"), "/")
	if len(parts) < 2 || !hostRe.MatchString(parts[0]) {
		return "", &FieldError{"address", `must look like \\host\share or //host/share`}
	}
	for _, p := range parts[1:] {
		if p == "." || p == ".." || !partRe.MatchString(p) {
			return "", &FieldError{"address", fmt.Sprintf("%q is not a usable folder name", p)}
		}
	}
	return "//" + strings.Join(parts, "/"), nil
}

// Validate normalises the address and checks the other fields.
func (c Config) Validate() (Config, error) {
	addr, err := NormaliseAddress(c.Address)
	if err != nil {
		return c, err
	}
	c.Address = addr
	c.Username, c.Domain, c.Options = strings.TrimSpace(c.Username), strings.TrimSpace(c.Domain), strings.TrimSpace(c.Options)
	if !userRe.MatchString(c.Username) {
		return c, &FieldError{"username", "must not contain commas, = or control characters"}
	}
	if !userRe.MatchString(c.Domain) {
		return c, &FieldError{"domain", "must not contain commas, = or control characters"}
	}
	if strings.ContainsAny(c.Password, "\n\r\x00") {
		return c, &FieldError{"password", "must be one line"}
	}
	if !optsRe.MatchString(c.Options) {
		return c, &FieldError{"options", "letters, digits and . _ - = , only"}
	}
	for _, o := range strings.Split(c.Options, ",") {
		k, _, _ := strings.Cut(o, "=")
		switch strings.ToLower(k) {
		case "credentials", "username", "user", "password", "pass", "domain", "uid", "gid", "ro", "rw":
			return c, &FieldError{"options", k + " is set by the panel"}
		}
	}
	return c, nil
}

// State is what the panel knows about the last mount attempt.
type State struct {
	EverChecked bool      `json:"ever_checked"`
	Mounted     bool      `json:"mounted"`
	LastError   string    `json:"last_error,omitempty"`
	CheckedAt   time.Time `json:"checked_at,omitempty"`
}

// Manager mounts the share at Root. Safe for concurrent use; one mount at a
// time.
type Manager struct {
	X       system.Exec
	Root    string // /mnt/omv
	RunDir  string // credentials files and the test mount point (/run/platform)
	Mounted func(path string) bool
	Now     func() time.Time

	mu    sync.Mutex
	state State
}

// State is the last attempt, with Mounted read fresh from the mount table.
func (m *Manager) State() State {
	m.mu.Lock()
	st := m.state
	m.mu.Unlock()
	st.Mounted = m.Mounted(m.Root)
	return st
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// credentials writes a 0600 credentials file for mount; the caller removes it.
func (m *Manager) credentials(c Config) (string, error) {
	if err := os.MkdirAll(m.RunDir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(m.RunDir, ".smb-credentials-*")
	if err != nil {
		return "", err
	}
	name := f.Name()
	body := fmt.Sprintf("username=%s\npassword=%s\n", c.Username, c.Password)
	if c.Domain != "" {
		body += "domain=" + c.Domain + "\n"
	}
	if err := f.Chmod(0o600); err == nil {
		_, err = f.WriteString(body)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			return name, nil
		}
	} else {
		_ = f.Close()
	}
	_ = os.Remove(name)
	return "", err
}

func (m *Manager) mount(ctx context.Context, c Config, at string, readOnly bool) error {
	cred, err := m.credentials(c)
	if err != nil {
		return fmt.Errorf("credentials file: %w", err)
	}
	defer func() { _ = os.Remove(cred) }()
	mode := "rw"
	if readOnly {
		mode = "ro"
	}
	// The CT's root owns every file on the share; the owner's options last.
	opts := "credentials=" + cred + ",uid=0,gid=0,file_mode=0770,dir_mode=0770,iocharset=utf8," + mode
	if c.Options != "" {
		opts += "," + c.Options
	}
	out, err := m.X.Run(ctx, "mount", "-t", "cifs", c.Address, at, "-o", opts)
	if err != nil {
		return errors.New(mountError(out, err))
	}
	return nil
}

// mountError is the useful line of mount's output.
func mountError(out []byte, err error) string {
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return err.Error()
}

// Mount mounts the share at Root, unmounting what is there first (so it is
// also Reconnect), and records the outcome.
func (m *Manager) Mount(ctx context.Context, c Config) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	err := m.mountLocked(ctx, c)
	m.state = State{EverChecked: true, CheckedAt: m.now()}
	if err != nil {
		m.state.LastError = err.Error()
	}
	return err
}

func (m *Manager) mountLocked(ctx context.Context, c Config) error {
	if !c.Configured() {
		return errors.New("no share set up: Settings -> Storage")
	}
	if m.Mounted(m.Root) {
		if out, err := m.X.Run(ctx, "umount", m.Root); err != nil {
			return fmt.Errorf("could not unmount the old share: %s", mountError(out, err))
		}
	}
	if err := os.MkdirAll(m.Root, 0o755); err != nil {
		return err
	}
	return m.mount(ctx, c, m.Root, false)
}

// Test mounts c read-only at a scratch folder, lists it and unmounts it.
// Nothing at Root changes.
func (m *Manager) Test(ctx context.Context, c Config) (string, error) {
	if !c.Configured() {
		return "", errors.New("enter the share's address first")
	}
	at := filepath.Join(m.RunDir, "smb-test")
	if err := os.MkdirAll(at, 0o700); err != nil {
		return "", err
	}
	if err := m.mount(ctx, c, at, true); err != nil {
		return "", err
	}
	defer func() { _, _ = m.X.Run(context.Background(), "umount", at) }()
	entries, err := os.ReadDir(at)
	if err != nil {
		return "", fmt.Errorf("mounted, but could not list it: %w", err)
	}
	return fmt.Sprintf("connected: %d entries at the top", len(entries)), nil
}
