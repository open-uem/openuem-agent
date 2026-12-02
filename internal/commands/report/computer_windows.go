//go:build windows

package report

import (
	"context"
	"fmt"
	"log"
	"strings"
)

type computerSystem struct {
	Manufacturer        string
	Model               string
	TotalPhysicalMemory uint64
}

type biosInfo struct {
	SerialNumber string
}

type baseboardInfo struct {
	Manufacturer string
	Product      string
	SerialNumber string
}

type processorInfo struct {
	Architecture  uint32
	Name          string
	NumberOfCores uint32
}

func (r *Report) getComputerInfo(debug bool) error {
	if debug {
		log.Println("[DEBUG]: computer system info has been requested")
	}
	if err := r.getComputerSystemInfo(); err != nil {
		log.Printf("[ERROR]: could not get information from WMI Win32_ComputerSystem: %v", err)
		return err
	} else {
		log.Printf("[INFO]: computer system info has been retrieved from WMI Win32_ComputerSystem")
	}

	if debug {
		log.Println("[DEBUG]: serial number has been requested")
	}
	if err := r.getSerialNumber(); err != nil {
		log.Printf("[ERROR]: could not get information from WMI Win32_Bios: %v", err)
		return err
	} else {
		log.Printf("[INFO]: serial number info has been retrieved from WMI Win32_Bios")
	}

	if err := r.applyBaseboardFallback(); err != nil {
		log.Printf("[INFO]: baseboard fallback information is not available: %v", err)
	} else {
		log.Printf("[INFO]: baseboard fallback info has been retrieved from WMI Win32_BaseBoard")
	}

	if debug {
		log.Println("[DEBUG]: processor info has been requested")
	}
	if err := r.getProcessorInfo(); err != nil {
		log.Printf("[ERROR]: could not get information from WMI Win32_Processor: %v", err)
		return err
	} else {
		log.Printf("[INFO]: processor info has been retrieved from WMI Win32_Processor")
	}
	return nil
}

func (r *Report) getComputerSystemInfo() error {
	// Get computer system information
	// Ref: https://learn.microsoft.com/es-es/windows/win32/cimwin32prov/win32-computersystem
	computerDst := []computerSystem{}

	namespace := `root\cimv2`
	qComputer := "SELECT Manufacturer, Model, TotalPhysicalMemory FROM Win32_ComputerSystem"

	ctx := context.Background()
	err := WMIQueryWithContext(ctx, qComputer, &computerDst, namespace)
	if err != nil {
		return err
	}

	if len(computerDst) != 1 {
		return fmt.Errorf("got wrong computer system result set")
	}

	v := &computerDst[0]
	r.Computer.Manufacturer = "Unknown"
	if !isGenericSystemValue(v.Manufacturer) {
		r.Computer.Manufacturer = strings.TrimSpace(v.Manufacturer)
	}
	r.Computer.Model = "Unknown"
	if !isGenericSystemValue(v.Model) {
		r.Computer.Model = strings.TrimSpace(v.Model)
	}
	r.Computer.Memory = v.TotalPhysicalMemory / 1024 / 1024
	return nil
}

func (r *Report) getSerialNumber() error {
	// Get SerialNumber from BIOSInfo
	// Ref: https://spurge.rentals/how-to-find-your-computers-bios-serial-number-a-guide-for-windows-macos-and-linux-users/
	var serialDst []biosInfo
	namespace := `root\cimv2`
	qSerial := "SELECT SerialNumber FROM Win32_Bios"

	ctx := context.Background()
	err := WMIQueryWithContext(ctx, qSerial, &serialDst, namespace)
	if err != nil {
		return err
	}

	if len(serialDst) != 1 {
		return fmt.Errorf("got wrong bios result set")
	}

	v := &serialDst[0]
	r.Computer.Serial = "Unknown"
	if !isGenericSystemValue(v.SerialNumber) {
		r.Computer.Serial = strings.TrimSpace(v.SerialNumber)
	}
	return nil
}

func (r *Report) applyBaseboardFallback() error {
	var baseboardDst []baseboardInfo
	namespace := `root\cimv2`
	qBaseboard := "SELECT Manufacturer, Product, SerialNumber FROM Win32_BaseBoard"

	ctx := context.Background()
	err := WMIQueryWithContext(ctx, qBaseboard, &baseboardDst, namespace)
	if err != nil {
		return err
	}

	if len(baseboardDst) < 1 {
		return fmt.Errorf("got wrong baseboard result set")
	}

	v := &baseboardDst[0]
	if isGenericSystemValue(r.Computer.Manufacturer) && !isGenericSystemValue(v.Manufacturer) {
		r.Computer.Manufacturer = strings.TrimSpace(v.Manufacturer)
	}
	if isGenericSystemValue(r.Computer.Model) && !isGenericSystemValue(v.Product) {
		r.Computer.Model = strings.TrimSpace(v.Product)
	}
	if isGenericSystemValue(r.Computer.Serial) && !isGenericSystemValue(v.SerialNumber) {
		r.Computer.Serial = strings.TrimSpace(v.SerialNumber)
	}
	return nil
}

func isGenericSystemValue(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "unknown", "system manufacturer", "system product name", "system serial number", "to be filled by o.e.m.", "default string", "none":
		return true
	}
	return false
}

func (r *Report) getProcessorInfo() error {
	// Get Processor Info
	// Ref: https://devblogs.microsoft.com/scripting/use-powershell-and-wmi-to-get-processor-information/
	var processorDst []processorInfo
	namespace := `root\cimv2`
	qProcessor := "SELECT Architecture, Name, NumberOfCores FROM Win32_Processor"

	ctx := context.Background()
	err := WMIQueryWithContext(ctx, qProcessor, &processorDst, namespace)
	if err != nil {
		return err
	}

	if len(processorDst) < 1 {
		return fmt.Errorf("got wrong processor result set")
	}

	v := processorDst[0]
	r.Computer.Processor = strings.TrimSpace(v.Name)
	r.Computer.ProcessorArch = getProcessorArch(v.Architecture)
	r.Computer.ProcessorCores = int64(v.NumberOfCores)
	return nil
}

func getProcessorArch(arch uint32) string {
	switch arch {
	case 0:
		return "x86"
	case 1:
		return "MIPS"
	case 2:
		return "Alfa"
	case 3:
		return "PowerPC"
	case 5:
		return "ARM"
	case 6:
		return "ia64"
	case 9:
		return "x64"
	case 12:
		return "ARM64"
	}
	return "Unknown"
}
