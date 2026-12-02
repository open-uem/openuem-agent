//go:build linux

package report

import (
	"os"
	"strings"
)

// getTPMInfo reads TPM information from sysfs as documented in
// https://github.com/open-uem/openuem-agent/issues/42
func (r *Report) getTPMInfo() error {
	version, err := os.ReadFile("/sys/class/tpm/tpm0/tpm_version_major")
	if err != nil {
		r.TPM.IsPresent = false
		return nil
	}

	r.TPM.IsPresent = true
	r.TPM.Version = strings.TrimSpace(string(version))

	// owned/enabled/active may not be readable on every kernel/driver
	// combination, in that case the flags stay false
	if owned, err := os.ReadFile("/sys/class/tpm/tpm0/device/owned"); err == nil {
		r.TPM.IsOwned = strings.TrimSpace(string(owned)) == "1"
	}
	if enabled, err := os.ReadFile("/sys/class/tpm/tpm0/device/enabled"); err == nil {
		r.TPM.IsEnabled = strings.TrimSpace(string(enabled)) == "1"
	}
	if active, err := os.ReadFile("/sys/class/tpm/tpm0/device/active"); err == nil {
		r.TPM.IsActivated = strings.TrimSpace(string(active)) == "1"
	}

	// TPM 2.0 devices don't expose the TPM 1.x owned/enabled/active files,
	// a present TPM 2.0 device is considered enabled and active
	if r.TPM.Version == "2" {
		r.TPM.IsEnabled = true
		r.TPM.IsActivated = true
	}

	return nil
}
