//go:build darwin

package report

import (
	"encoding/json"
	"log"
	"os/exec"

	openuem_nats "github.com/open-uem/nats"
)

func (r *Report) getGraphicsCardsInfo(debug bool) error {
	if debug {
		log.Println("[DEBUG]: graphics cards info has been requested")
	}

	r.GraphicsCards = []openuem_nats.GraphicsCard{}

	out, err := exec.Command("system_profiler", "SPDisplaysDataType", "-json").Output()
	if err != nil {
		log.Printf("[ERROR]: could not run system_profiler: %v", err)
		return err
	}

	var data struct {
		SPDisplaysDataType []struct {
			Model         json.RawMessage `json:"sppci_model"`
			Vendor        json.RawMessage `json:"spdisplays_vendor"`
			VRAM          json.RawMessage `json:"spdisplays_vram"`
			DriverVersion json.RawMessage `json:"spdisplays_driver_version"`
			Name          json.RawMessage `json:"_name"`
		} `json:"SPDisplaysDataType"`
	}

	if err := json.Unmarshal(out, &data); err != nil {
		log.Printf("[ERROR]: could not parse system_profiler output: %v", err)
		return err
	}

	decode := func(raw json.RawMessage) string {
		if len(raw) == 0 {
			return ""
		}
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			return s
		}
		var arr []string
		if err := json.Unmarshal(raw, &arr); err == nil && len(arr) > 0 {
			return arr[0]
		}
		return ""
	}

	for _, gpu := range data.SPDisplaysDataType {
		myGPU := openuem_nats.GraphicsCard{
			Vendor:        decode(gpu.Vendor),
			Memory:        decode(gpu.VRAM),
			DriverVersion: decode(gpu.DriverVersion),
		}
		myGPU.Model = decode(gpu.Model)
		if myGPU.Model == "" {
			myGPU.Model = decode(gpu.Name)
		}

		r.GraphicsCards = append(r.GraphicsCards, myGPU)
	}

	log.Printf("[INFO]: graphics cards information has been retrieved using system_profiler")
	return nil
}
