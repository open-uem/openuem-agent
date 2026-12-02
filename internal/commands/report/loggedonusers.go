package report

import (
	"fmt"
	"sort"
	"strings"
	"time"

	openuem_nats "github.com/open-uem/nats"
)

const maxLoggedOnUsers = 25

func (r *Report) logLoggedOnUsers() {
	fmt.Printf("\n** 👥 Logged-on users **********************************************************************************************\n")
	if len(r.LoggedOnUsers) > 0 {
		for i, v := range r.LoggedOnUsers {
			fmt.Printf("%-40s |  %s \n", "Name", v.Name)
			fmt.Printf("%-40s |  %s \n", "Last Logon", v.LastLogon)
			if len(r.LoggedOnUsers) > 1 && i+1 != len(r.LoggedOnUsers) {
				fmt.Println("----------------------------------------------")
			}
		}
	} else {
		fmt.Println("No logged-on users information found")
	}
}

func normalizeLoggedOnUsers(users []openuem_nats.LoggedOnUser) []openuem_nats.LoggedOnUser {
	best := make(map[string]time.Time)
	for _, user := range users {
		name := strings.TrimSpace(user.Name)
		if name == "" || user.LastLogon.IsZero() || isPseudoLoggedOnUser(name) {
			continue
		}
		if current, ok := best[name]; !ok || user.LastLogon.After(current) {
			best[name] = user.LastLogon
		}
	}

	names := make([]string, 0, len(best))
	for name := range best {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if best[names[i]].Equal(best[names[j]]) {
			return names[i] < names[j]
		}
		return best[names[i]].After(best[names[j]])
	})
	if len(names) > maxLoggedOnUsers {
		names = names[:maxLoggedOnUsers]
	}

	normalized := make([]openuem_nats.LoggedOnUser, 0, len(names))
	for _, name := range names {
		normalized = append(normalized, openuem_nats.LoggedOnUser{Name: name, LastLogon: best[name]})
	}
	return normalized
}

func isPseudoLoggedOnUser(name string) bool {
	base := strings.ToLower(strings.TrimSpace(name))
	if i := strings.LastIndex(base, "\\"); i >= 0 {
		base = base[i+1:]
	}
	if base == "" || strings.HasSuffix(base, "$") {
		return true
	}
	if strings.HasPrefix(base, "dwm-") || strings.HasPrefix(base, "umfd-") {
		return true
	}
	switch base {
	case "system", "local service", "network service", "anonymous logon", "reboot", "shutdown", "runlevel":
		return true
	}
	return false
}
