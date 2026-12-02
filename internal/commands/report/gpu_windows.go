//go:build windows

package report

import (
	"context"
	"fmt"
	"log"
	"strings"

	openuem_nats "github.com/open-uem/nats"
	"golang.org/x/sys/windows/registry"
)

func (r *Report) getGraphicsCardsInfo(debug bool) error {
	if debug {
		log.Println("[DEBUG]: graphics cards info has been requested")
	}

	// Get graphics cards information
	// Ref: https://learn.microsoft.com/en-us/windows/win32/cimwin32prov/win32-videocontroller
	var gpuDst []struct {
		Name                 string
		AdapterCompatibility string
		AdapterRAM           uint32
		DriverVersion        string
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
		if memory := graphicsMemoryFromRegistry(v.Name); memory > 0 {
			myGPU.Memory = fmt.Sprintf("%d MB", memory/(1024*1024))
		} else if v.AdapterRAM > 0 {
			myGPU.Memory = fmt.Sprintf("%d MB", v.AdapterRAM/(1024*1024))
		}

		r.GraphicsCards = append(r.GraphicsCards, myGPU)
	}
	log.Printf("[INFO]: graphics cards information has been retrieved from WMI Win32_VideoController")
	return nil
}

func graphicsMemoryFromRegistry(model string) uint64 {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, "SYSTEM\\CurrentControlSet\\Control\\Class\\{4d36e968-e325-11ce-bfc1-08002be10318}", registry.ENUMERATE_SUB_KEYS|registry.QUERY_VALUE)
	if err != nil {
		return 0
	}
	defer key.Close()

	names, err := key.ReadSubKeyNames(-1)
	if err != nil {
		return 0
	}

	for _, name := range names {
		subkey, err := registry.OpenKey(key, name, registry.QUERY_VALUE)
		if err != nil {
			continue
		}

		description, _, err := subkey.GetStringValue("DriverDesc")
		if err == nil && strings.EqualFold(strings.TrimSpace(description), strings.TrimSpace(model)) {
			memory, _, err := subkey.GetIntegerValue("HardwareInformation.qwMemorySize")
			subkey.Close()
			if err == nil {
				return memory
			}
			return 0
		}
		subkey.Close()
	}

	return 0
}
