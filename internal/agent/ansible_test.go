package agent

import (
	"errors"
	"strings"
	"testing"
)

func TestAnsibleExecutionErrorReportsStartupFailure(t *testing.T) {
	executeErr := errors.New("fork/exec /usr/local/bin/ansible-playbook: no such file or directory")

	err := ansibleExecutionError(executeErr, nil, "", 0)
	if err == nil {
		t.Fatal("expected an error when ansible-playbook cannot start and no tasks were parsed")
	}
	if !strings.Contains(err.Error(), "no such file or directory") {
		t.Fatalf("expected startup error text to be preserved, got %q", err.Error())
	}
}

func TestAnsibleExecutionErrorIncludesStderrWhenCallbackIsUnavailable(t *testing.T) {
	executeErr := errors.New("exit status 4")
	stderr := "Invalid callback for stdout specified: json"

	err := ansibleExecutionError(executeErr, nil, stderr, 0)
	if err == nil {
		t.Fatal("expected an error when the json stdout callback is unavailable")
	}
	if !strings.Contains(err.Error(), "Invalid callback for stdout specified: json") {
		t.Fatalf("expected stderr details in error, got %q", err.Error())
	}
}

func TestAnsibleExecutionErrorAllowsParsedFailedTasksToBeReported(t *testing.T) {
	executeErr := errors.New("exit status 2")

	err := ansibleExecutionError(executeErr, nil, "", 1)
	if err != nil {
		t.Fatalf("expected parsed task results to be authoritative, got %v", err)
	}
}

func TestAnsibleExecutionErrorReportsUnparseableOutput(t *testing.T) {
	parseErr := errors.New("error decoding results")

	err := ansibleExecutionError(nil, parseErr, "", 0)
	if err == nil {
		t.Fatal("expected an error when Ansible output cannot be parsed")
	}
	if !strings.Contains(err.Error(), "error decoding results") {
		t.Fatalf("expected parse error text to be preserved, got %q", err.Error())
	}
}

func TestMissingAnsibleCollectionsDetectsCommunityGeneralAndPosix(t *testing.T) {
	listOutput := `# /root/.ansible/collections
Collection        Version
----------------- -------
community.general 8.5.0
`

	missing := missingAnsibleCollections(listOutput, []string{"community.general", "ansible.posix"})
	if len(missing) != 1 || missing[0] != "ansible.posix" {
		t.Fatalf("expected only ansible.posix to be missing, got %#v", missing)
	}
}

func TestMissingAnsibleCollectionsTreatsEmptyOutputAsMissing(t *testing.T) {
	missing := missingAnsibleCollections("", []string{"community.general", "ansible.posix"})
	if len(missing) != 2 {
		t.Fatalf("expected both collections to be missing, got %#v", missing)
	}
}
