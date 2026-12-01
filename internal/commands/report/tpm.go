package report

import (
	"fmt"
)

func (r *Report) logTPM() {
	fmt.Printf("\n** 🔐 TPM ***********************************************************************************************************\n")
	fmt.Printf("%-40s |  %v \n", "TPM present", r.TPM.IsPresent)
	fmt.Printf("%-40s |  %v \n", "TPM enabled", r.TPM.IsEnabled)
	fmt.Printf("%-40s |  %v \n", "TPM activated", r.TPM.IsActivated)
	fmt.Printf("%-40s |  %v \n", "TPM owned", r.TPM.IsOwned)
	fmt.Printf("%-40s |  %v \n", "TPM version", r.TPM.Version)
}
