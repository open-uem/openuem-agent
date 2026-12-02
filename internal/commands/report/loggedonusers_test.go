package report

import (
	"testing"
	"time"

	openuem_nats "github.com/open-uem/nats"
)

func TestNormalizeLoggedOnUsersKeepsMostRecentAndFiltersPseudoUsers(t *testing.T) {
	old := time.Date(2025, 1, 1, 10, 0, 0, 0, time.UTC)
	recent := old.Add(time.Hour)
	users := normalizeLoggedOnUsers([]openuem_nats.LoggedOnUser{
		{Name: `DOMAIN\alice`, LastLogon: old},
		{Name: `DOMAIN\alice`, LastLogon: recent},
		{Name: `NT AUTHORITY\SYSTEM`, LastLogon: recent},
		{Name: `DESKTOP\MACHINE$`, LastLogon: recent},
		{Name: `DWM-1`, LastLogon: recent},
		{Name: "reboot", LastLogon: recent},
		{Name: `DOMAIN\bob`, LastLogon: old.Add(30 * time.Minute)},
	})

	if len(users) != 2 {
		t.Fatalf("expected 2 users, got %d", len(users))
	}
	if users[0].Name != `DOMAIN\alice` || !users[0].LastLogon.Equal(recent) {
		t.Fatalf("expected newest alice logon first, got %+v", users[0])
	}
	if users[1].Name != `DOMAIN\bob` {
		t.Fatalf("expected bob second, got %+v", users[1])
	}
}

func TestNormalizeLoggedOnUsersLimit(t *testing.T) {
	input := make([]openuem_nats.LoggedOnUser, 0, maxLoggedOnUsers+5)
	base := time.Date(2025, 1, 1, 10, 0, 0, 0, time.UTC)
	for i := 0; i < maxLoggedOnUsers+5; i++ {
		input = append(input, openuem_nats.LoggedOnUser{Name: string(rune('a' + i)), LastLogon: base.Add(time.Duration(i) * time.Minute)})
	}
	if got := len(normalizeLoggedOnUsers(input)); got != maxLoggedOnUsers {
		t.Fatalf("expected %d users, got %d", maxLoggedOnUsers, got)
	}
}
