//go:build windows

package report

import (
	"encoding/json"
	"fmt"
	"log"
	"os/exec"
	"time"

	openuem_nats "github.com/open-uem/nats"
)

type windowsLoggedOnUser struct {
	Name      string `json:"Name"`
	LastLogon string `json:"LastLogon"`
}

const windowsLogonEventsScript = `$xml = @'
<QueryList>
  <Query Id="0" Path="Security">
    <Select Path="Security">*[System[(EventID=4624)]] and *[EventData[Data[@Name='LogonType'] and (Data=2 or Data=10 or Data=11)]]</Select>
  </Query>
</QueryList>
'@
try {
	$events = Get-WinEvent -FilterXml $xml -MaxEvents 200 -ErrorAction Stop
	$result = foreach ($event in $events) {
		$user = [string]$event.Properties[5].Value
		$domain = [string]$event.Properties[6].Value
		if ($user) {
			$name = $user
			if ($domain) { $name = "$domain\$user" }
			[PSCustomObject]@{
				Name = $name
				LastLogon = $event.TimeCreated.ToUniversalTime().ToString('o')
			}
		}
	}
	if ($null -eq $result) {
		'[]'
	} else {
		ConvertTo-Json -InputObject @($result) -Compress
	}
} catch {
	'[]'
}`

func (r *Report) getLoggedOnUsersInfo(debug bool) error {
	if debug {
		log.Println("[DEBUG]: logged-on users info has been requested")
	}

	r.LoggedOnUsers = []openuem_nats.LoggedOnUser{}

	out, err := exec.Command("PowerShell", "-NoProfile", "-NonInteractive", "-Command", windowsLogonEventsScript).Output()
	if err != nil {
		log.Printf("[INFO]: could not query Windows Security log for logon events: %v", err)
		return nil
	}

	users, err := parseWindowsLoggedOnUsers(out)
	if err != nil {
		log.Printf("[INFO]: could not parse Windows logon events: %v", err)
		return nil
	}

	r.LoggedOnUsers = users
	log.Printf("[INFO]: logged-on users information has been retrieved from Windows Security log")
	return nil
}

func parseWindowsLoggedOnUsers(out []byte) ([]openuem_nats.LoggedOnUser, error) {
	var items []windowsLoggedOnUser
	if err := json.Unmarshal(out, &items); err != nil {
		var item windowsLoggedOnUser
		if err := json.Unmarshal(out, &item); err != nil {
			return nil, fmt.Errorf("unexpected logon events JSON: %w", err)
		}
		if item.Name != "" {
			items = []windowsLoggedOnUser{item}
		}
	}

	users := make([]openuem_nats.LoggedOnUser, 0, len(items))
	for _, item := range items {
		lastLogon, err := time.Parse(time.RFC3339Nano, item.LastLogon)
		if err != nil {
			continue
		}
		users = append(users, openuem_nats.LoggedOnUser{Name: item.Name, LastLogon: lastLogon})
	}
	return normalizeLoggedOnUsers(users), nil
}
