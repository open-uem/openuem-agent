//go:build windows

package report

import (
	"context"
	"log"
	"strings"
)

type tpmInfo struct {
	IsActivated_InitialValue bool
	IsEnabled_InitialValue   bool
	IsOwned_InitialValue     bool
	SpecVersion              string
}

func (r *Report) getTPMInfo(debug bool) error {
	if debug {
		log.Println("[DEBUG]: TPM info has been requested")
	}
	if err := r.getTPMFromWMI(); err != nil {
		log.Printf("[ERROR]: could not get TPM information from WMI Win32_Tpm: %v", err)
		return err
	}
	log.Println("[INFO]: TPM information has been retrieved from WMI Win32_Tpm")
	return nil
}

func (r *Report) getTPMFromWMI() error {
	var tpmDst []tpmInfo

	namespace := `root\cimv2\Security\MicrosoftTpm`
	q := "SELECT IsActivated_InitialValue, IsEnabled_InitialValue, IsOwned_InitialValue, SpecVersion FROM Win32_Tpm"
	err := WMIQueryWithContext(context.Background(), q, &tpmDst, namespace)
	if err != nil {
		return err
	}

	if len(tpmDst) == 0 {
		r.TPM.IsPresent = false
		return nil
	}

	r.TPM.IsPresent = true
	r.TPM.IsActivated = tpmDst[0].IsActivated_InitialValue
	r.TPM.IsEnabled = tpmDst[0].IsEnabled_InitialValue
	r.TPM.IsOwned = tpmDst[0].IsOwned_InitialValue

	// SpecVersion may hold a list of supported spec versions, the highest
	// one is the most relevant (e.g. "2.0" for TPM 2.0)
	versions := strings.Split(tpmDst[0].SpecVersion, ",")
	r.TPM.Version = strings.TrimSpace(versions[len(versions)-1])

	return nil
}
