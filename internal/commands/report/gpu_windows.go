//go:build windows

package report

import (
	"context"
	"fmt"
	"log"

	openuem_nats "github.com/open-uem/nats"
)

func (r *Report) getGraphicsCardsInfo(debug bool) error {
	if debug {
		log.Println("[DEBUG]: graphics cards info has been requested")
	}

	// Get graphics cards information
	// Ref: https://learn.microsoft.com/en-us/windows/win32/cimwin32prov/win32-videocontroller
	var gpuDst []struct {
		Name                string
		AdapterCompatibility string
		AdapterRAM          uint32
		DriverVersion       string
	}

	r.GraphicsCards = []openuem_nats.GraphicsCard{}

	namespace := `root\cimv2`
	qGPU := "SELECT Name, AdapterCompatibility, AdapterRAM, DriverVersion FROM Win32_VideoController"

	ctx := context.Background()
	err := WMIQueryWithContext(ctx, qGPU, &gpuDst, namespace)
	if err != nil {
		log.Printf("[ERROR]: could not get information from WMI Win32_VideoController: %v", err)
		return err
	}
	for _, v := range gpuDst {
		myGPU := openuem_nats.GraphicsCard{}
		myGPU.Model = v.Name
		myGPU.Vendor = v.AdapterCompatibility
		myGPU.DriverVersion = v.DriverVersion
		if v.AdapterRAM > 0 {
			myGPU.Memory = fmt.Sprintf("%d MB", v.AdapterRAM/(1024*1024))
		}

		r.GraphicsCards = append(r.GraphicsCards, myGPU)
	}
	log.Printf("[INFO]: graphics cards information has been retrieved from WMI Win32_VideoController")
	return nil
}
