//go:build linux

package report

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"time"

	openuem_nats "github.com/open-uem/nats"
)

func (r *Report) getLoggedOnUsersInfo(debug bool) error {
	if debug {
		log.Println("[DEBUG]: logged-on users info has been requested")
	}

	r.LoggedOnUsers = []openuem_nats.LoggedOnUser{}

	out, err := lastCommandOutput()
	if err != nil {
		log.Printf("[INFO]: could not read Linux login history: %v", err)
		return nil
	}

	r.LoggedOnUsers = parseLastOutput(string(out))
	log.Printf("[INFO]: logged-on users information has been retrieved from Linux login history")
	return nil
}

func lastCommandOutput() ([]byte, error) {
	cmd := exec.Command("last", "-w", "-n", "200", "--time-format", "iso")
	cmd.Env = append(os.Environ(), "LC_TIME=C")
	if out, err := cmd.Output(); err == nil {
		return out, nil
	}

	// Ubuntu 24.10 and later may provide wtmpdb instead of util-linux last.
	since := time.Now().AddDate(-1, 0, 0).Format("2006-01-02 00:00")
	cmd = exec.Command("wtmpdb", "last", "--fullnames", "--time-format=iso", "--since", since)
	cmd.Env = append(os.Environ(), "LC_TIME=C")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("neither last nor wtmpdb are available")
	}
	return out, nil
}

func parseLastOutput(output string) []openuem_nats.LoggedOnUser {
	users := []openuem_nats.LoggedOnUser{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || strings.HasPrefix(line, "wtmp begins") {
			continue
		}

		var lastLogon time.Time
		found := false
		for _, field := range fields[1:] {
			if parsed, ok := parseLastTimestamp(field); ok {
				lastLogon = parsed
				found = true
				break
			}
		}
		if !found {
			continue
		}

		users = append(users, openuem_nats.LoggedOnUser{Name: fields[0], LastLogon: lastLogon})
	}
	return normalizeLoggedOnUsers(users)
}

func parseLastTimestamp(value string) (time.Time, bool) {
	layouts := []string{
		time.RFC3339,
		"2006-01-02T15:04:05-0700",
		"2006-01-02T15:04:05Z0700",
	}
	for _, layout := range layouts {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed, true
		}
	}
	return time.Time{}, false
}
