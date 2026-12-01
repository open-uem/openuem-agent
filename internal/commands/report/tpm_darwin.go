//go:build darwin

package report

// getTPMInfo reports no TPM on macOS: Apple Silicon and T2 Macs use the
// Secure Enclave instead of a standard TPM and expose no TPM interface.
func (r *Report) getTPMInfo() error {
	r.TPM.IsPresent = false
	return nil
}
