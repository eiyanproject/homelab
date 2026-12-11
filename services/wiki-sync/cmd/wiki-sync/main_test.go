package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func withStdin(t *testing.T, text string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "in")
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = f
	t.Cleanup(func() { os.Stdin = old; _ = f.Close() })
}

func TestSetkeyDevkeyVersion(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "etc", "api-key")
	withStdin(t, "ol_api_abc\n")
	if err := run([]string{"setkey", "--key-file", key}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(key)
	if strings.TrimSpace(string(b)) != "ol_api_abc" {
		t.Errorf("key file: %q", b)
	}
	if fi, _ := os.Stat(key); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	withStdin(t, "\n")
	if err := run([]string{"setkey", "--key-file", key}); err == nil {
		t.Error("empty key accepted")
	}
	dev := filepath.Join(dir, "dev-key")
	if err := run([]string{"devkey", "--dev-key-file", dev}); err != nil {
		t.Fatal(err)
	}
	first, _ := os.ReadFile(dev)
	if !strings.HasPrefix(string(first), "wsd_") {
		t.Errorf("dev key %q", first)
	}
	if err := run([]string{"devkey", "--dev-key-file", dev}); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(dev); string(again) != string(first) {
		t.Error("devkey replaced an existing key")
	}
	if err := run([]string{"version"}); err != nil {
		t.Error(err)
	}
	if err := run(nil); err == nil {
		t.Error("no command accepted")
	}
	if err := run([]string{"nope"}); err == nil {
		t.Error("unknown command accepted")
	}
}

func TestOnceWithoutKey(t *testing.T) {
	dir := t.TempDir()
	err := run([]string{"once", "--vaults", dir, "--key-file", filepath.Join(dir, "none"), "--state", filepath.Join(dir, "s.json")})
	if err == nil || !strings.Contains(err.Error(), "API key") {
		t.Fatalf("%v", err)
	}
}
