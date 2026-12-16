package rustdesk

import (
	"fmt"
	"strings"
)

func parseRustDeskID(output []byte) (string, error) {
	lines := strings.Split(string(output), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		candidate := strings.TrimSpace(lines[i])
		if candidate == "" {
			continue
		}

		numeric := true
		for _, r := range candidate {
			if r < '0' || r > '9' {
				numeric = false
				break
			}
		}
		if numeric {
			return candidate, nil
		}
	}

	return "", fmt.Errorf("RustDesk ID not found in output: %s", strings.TrimSpace(string(output)))
}

func rustDeskPasswordOutputSucceeded(output []byte) bool {
	for _, line := range strings.Split(string(output), "\n") {
		if strings.TrimSpace(line) == "Done!" {
			return true
		}
	}
	return false
}
