package report

import (
	"fmt"
)

func (r *Report) logGraphicsCards() {
	fmt.Printf("\n** 🎮 Graphics Cards ************************************************************************************************\n")
	if len(r.GraphicsCards) > 0 {
		for i, v := range r.GraphicsCards {
			fmt.Printf("%-40s |  %s \n", "Model", v.Model)
			fmt.Printf("%-40s |  %s \n", "Vendor", v.Vendor)
			fmt.Printf("%-40s |  %s \n", "Memory", v.Memory)
			fmt.Printf("%-40s |  %s \n", "Driver version", v.DriverVersion)
			if len(r.GraphicsCards) > 1 && i+1 != len(r.GraphicsCards) {
				fmt.Printf("---------------------------------------------------------------------------------------------------------------------\n")
			}
		}
	} else {
		fmt.Printf("%-40s\n", "No graphics cards found")
	}
}
