package main

import "testing"

func TestRestrictKey(t *testing.T) {
	line := "ssh-ed25519 AAAA zeitly-server"
	if got, err := restrictKey(line, ""); err != nil || got != line {
		t.Fatalf("empty: %q %v", got, err)
	}
	if got, err := restrictKey(line, " 192.168.2.25, 10.0.0.0/8 "); err != nil || got != `from="192.168.2.25,10.0.0.0/8" `+line {
		t.Fatalf("list: %q %v", got, err)
	}
	if _, err := restrictKey(line, `1.2.3.4" command="sh`); err == nil {
		t.Fatal("injection accepted")
	}
}
