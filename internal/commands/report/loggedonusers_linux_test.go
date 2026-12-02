//go:build linux

package report

import "testing"

func TestParseLastOutput(t *testing.T) {
	output := `alice   pts/0        192.168.1.10     2025-12-02T16:05:35+01:00 still logged in
bob     pts/1        192.168.1.11     2025-12-01T16:05:35+0100 - 2025-12-01T17:05:35+0100 (01:00)
reboot  system boot  6.8.0            2025-12-01T15:05:35+01:00 still running

wtmp begins 2025-01-01T10:10:13+01:00
`
	users := parseLastOutput(output)
	if len(users) != 2 {
		t.Fatalf("expected 2 users, got %+v", users)
	}
	if users[0].Name != "alice" || users[1].Name != "bob" {
		t.Fatalf("unexpected users: %+v", users)
	}
}
