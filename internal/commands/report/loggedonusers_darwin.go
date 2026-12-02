//go:build darwin

package report

import (
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	openuem_nats "github.com/open-uem/nats"
)

func (r *Report) getLoggedOnUsersInfo(debug bool) error {
	if debug {
		log.Println("[DEBUG]: logged-on users info has been requested")
	}

	r.LoggedOnUsers = []openuem_nats.LoggedOnUser{}

	cmd := exec.Command("last", "-n", "200")
	cmd.Env = append(os.Environ(), "LC_TIME=C")
	out, err := cmd.Output()
	if err != nil {
		log.Printf("[INFO]: could not read macOS login history: %v", err)
		return nil
	}

	r.LoggedOnUsers = parseDarwinLastOutput(string(out), time.Now())
	log.Printf("[INFO]: logged-on users information has been retrieved from macOS login history")
	return nil
}

func parseDarwinLastOutput(output string, now time.Time) []openuem_nats.LoggedOnUser {
	users := []openuem_nats.LoggedOnUser{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 || strings.HasPrefix(line, "wtmp begins") {
			continue
		}

		lastLogon, ok := parseDarwinLastTimestamp(fields, now)
		if !ok {
			continue
		}
		users = append(users, openuem_nats.LoggedOnUser{Name: fields[0], LastLogon: lastLogon})
	}
	return normalizeLoggedOnUsers(users)
}

func parseDarwinLastTimestamp(fields []string, now time.Time) (time.Time, bool) {
	weekdays := map[string]bool{"mon": true, "tue": true, "wed": true, "thu": true, "fri": true, "sat": true, "sun": true}
	months := map[string]time.Month{
		"jan": time.January, "feb": time.February, "mar": time.March, "apr": time.April,
		"may": time.May, "jun": time.June, "jul": time.July, "aug": time.August,
		"sep": time.September, "oct": time.October, "nov": time.November, "dec": time.December,
	}

	for i := 0; i+3 < len(fields); i++ {
		weekday := strings.ToLower(fields[i])
		monthName := strings.ToLower(fields[i+1])
		month, ok := months[monthName]
		if !weekdays[weekday] || !ok {
			continue
		}

		day, err := strconv.Atoi(fields[i+2])
		if err != nil {
			continue
		}
		timeParts := strings.Split(fields[i+3], ":")
		if len(timeParts) < 2 {
			continue
		}
		hour, err := strconv.Atoi(timeParts[0])
		if err != nil {
			continue
		}
		minute, err := strconv.Atoi(timeParts[1])
		if err != nil {
			continue
		}

		location := now.Location()
		parsed := time.Date(now.Year(), month, day, hour, minute, 0, 0, location)
		if parsed.After(now.Add(24 * time.Hour)) {
			parsed = parsed.AddDate(-1, 0, 0)
		}
		return parsed, true
	}
	return time.Time{}, false
}
