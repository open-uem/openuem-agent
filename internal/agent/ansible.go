package agent

import (
	"errors"
	"strings"
)

func ansibleExecutionError(executeErr, parseErr error, stderr string, parsedTasks int) error {
	if executeErr == nil && parseErr == nil {
		return nil
	}

	if executeErr != nil && parseErr == nil && parsedTasks > 0 {
		return nil
	}

	parts := []string{}
	if executeErr != nil {
		parts = append(parts, "ansible execution failed: "+executeErr.Error())
	}
	if trimmed := strings.TrimSpace(stderr); trimmed != "" {
		parts = append(parts, "ansible stderr: "+trimmed)
	}
	if parseErr != nil {
		parts = append(parts, "could not parse Ansible JSON output: "+parseErr.Error())
	}

	return errors.New(strings.Join(parts, "; "))
}

func missingAnsibleCollections(listOutput string, required []string) []string {
	installed := map[string]bool{}
	for _, line := range strings.Split(listOutput, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 {
			installed[fields[0]] = true
		}
	}

	missing := []string{}
	for _, collection := range required {
		if !installed[collection] {
			missing = append(missing, collection)
		}
	}
	return missing
}
