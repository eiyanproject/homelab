package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eiyanproject/homelab/services/panel/internal/store"
)

func TestAdduserPrintsKeyOnOwnLine(t *testing.T) {
	db := filepath.Join(t.TempDir(), "panel.db")
	var out bytes.Buffer
	if err := run([]string{"adduser", "--db", db}, strings.NewReader("correct horse battery\n"), &out); err != nil {
		t.Fatal(err)
	}
	st, _, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	o, ok, err := st.Owner()
	if err != nil || !ok {
		t.Fatalf("owner %v %v", ok, err)
	}
	lines := strings.Split(out.String(), "\n")
	found := false
	for _, l := range lines {
		if l == o.TOTPSecret {
			found = true
		}
	}
	if !found {
		t.Fatalf("secret not on its own line:\n%s", out.String())
	}
	if strings.Contains(out.String(), "correct horse") {
		t.Fatal("password echoed")
	}
}

func TestAdduserShortPasswordRefused(t *testing.T) {
	db := filepath.Join(t.TempDir(), "panel.db")
	if err := run([]string{"adduser", "--db", db}, strings.NewReader("short\n"), &bytes.Buffer{}); err == nil {
		t.Fatal("short password accepted")
	}
}

func TestAddkey(t *testing.T) {
	db := filepath.Join(t.TempDir(), "panel.db")
	var out bytes.Buffer
	if err := run([]string{"addkey", "--db", db, "--name", "host-timer", "--actions", "runner_repos"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	tok := strings.TrimSpace(strings.Split(strings.TrimSpace(out.String()), "\n")[1])
	st, _, _ := store.Open(db)
	defer func() { _ = st.Close() }()
	k, err := st.KeyByToken(tok)
	if err != nil || k.Name != "host-timer" || len(k.Actions) != 1 {
		t.Fatalf("%+v %v", k, err)
	}
	if err := run([]string{"addkey", "--db", db, "--name", "x", "--actions", "read,rm_rf"}, nil, &out); err == nil {
		t.Fatal("unknown action accepted")
	}
}

func TestUnknownCommand(t *testing.T) {
	if err := run([]string{"frobnicate"}, nil, &bytes.Buffer{}); err == nil {
		t.Fatal("want an error")
	}
}
