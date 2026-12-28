package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWritePamMessage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run/zeitly/pam-message")
	if err := writePamMessage(path, "Locked by your parents."); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "Locked by your parents.\n" {
		t.Fatalf("%q %v", b, err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o644 {
		t.Errorf("mode %v", fi.Mode())
	}
	// A second denial replaces the text as a whole.
	if err := writePamMessage(path, "Von deinen Eltern gesperrt."); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "Von deinen Eltern gesperrt.\n" {
		t.Fatalf("%q", b)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("temp files left: %v", entries)
	}
}

// TestRemoveStalePamMessage: an allowed login must not delete the message
// another, denied login has just written for its pam_nologin; only stale
// messages go.
func TestRemoveStalePamMessage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pam-message")
	if err := writePamMessage(path, "x"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	removeStalePamMessage(path, now)
	if _, err := os.Stat(path); err != nil {
		t.Fatal("fresh message removed")
	}
	removeStalePamMessage(path, now.Add(pamMessageMaxAge+time.Second))
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("stale message kept")
	}
	removeStalePamMessage(path, now) // missing file: no panic
}

func TestBootTime(t *testing.T) {
	p := filepath.Join(t.TempDir(), "stat")
	if err := os.WriteFile(p, []byte("cpu  1 2 3\nbtime 1798195054\nprocesses 7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := bootTime(p).Unix(); got != 1798195054 {
		t.Errorf("bootTime = %d", got)
	}
	if !bootTime(p + ".missing").IsZero() {
		t.Error("missing file must give the zero time")
	}
}
