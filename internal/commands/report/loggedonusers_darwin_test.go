//go:build darwin

package report

import (
	"testing"
	"time"
)

func TestParseDarwinLastOutput(t *testing.T) {
	now := time.Date(2025, time.December, 2, 18, 0, 0, 0, time.Local)
	output := `alice   ttys000                  Tue Dec  2 16:05   still logged in
bob     ttys001  192.168.1.10    Mon Dec  1 16:05 - 17:05  (01:00)
reboot  ~                         Mon Dec  1 15:00
`
	users := parseDarwinLastOutput(output, now)
	if len(users) != 2 {
		t.Fatalf("expected 2 users, got %+v", users)
	}
	if users[0].Name != "alice" || users[0].LastLogon.Hour() != 16 || users[0].LastLogon.Minute() != 5 {
		t.Fatalf("unexpected users: %+v", users)
	}
}
