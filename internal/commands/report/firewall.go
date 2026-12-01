package report

import (
	"fmt"
)

func (r *Report) logFirewall() {
	fmt.Printf("\n** 🔥 Firewall ******************************************************************************************************\n")
	fmt.Printf("%-40s |  %v \n", "Firewall", r.Firewall.Name)
	fmt.Printf("%-40s |  %v \n", "Firewall is active", r.Firewall.IsActive)
}
