//go:build windows

package report

import "testing"

func TestParseWindowsLoggedOnUsers(t *testing.T) {
	out := []byte(`[{"Name":"MicrosoftAccount\\user@example.com","LastLogon":"2025-12-02T15:05:35.4612816Z"},{"Name":"NT AUTHORITY\\SYSTEM","LastLogon":"2025-12-02T15:05:35.4612816Z"}]`)
	users, err := parseWindowsLoggedOnUsers(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || users[0].Name != `MicrosoftAccount\user@example.com` {
		t.Fatalf("unexpected users: %+v", users)
	}
}

func TestParseWindowsLoggedOnUsersSingleObject(t *testing.T) {
	out := []byte(`{"Name":"DESKTOP\\alice","LastLogon":"2025-12-02T15:05:35Z"}`)
	users, err := parseWindowsLoggedOnUsers(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || users[0].Name != `DESKTOP\alice` {
		t.Fatalf("unexpected users: %+v", users)
	}
}
