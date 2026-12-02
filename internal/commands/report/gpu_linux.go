//go:build linux

package report

import (
	"log"
	"os/exec"
	"regexp"
	"strings"

	openuem_nats "github.com/open-uem/nats"
)

func (r *Report) getGraphicsCardsInfo(debug bool) error {
	if debug {
		log.Println("[DEBUG]: graphics cards info has been requested")
	}

	r.GraphicsCards = []openuem_nats.GraphicsCard{}

	// Use lspci -mm to list VGA/3D controllers in machine-readable format
	// Fields are quoted: "slot" "class" "vendor" "device" ...
	out, err := exec.Command("lspci", "-mm").Output()
	if err != nil {
		log.Printf("[ERROR]: could not run lspci: %v", err)
		return err
	}

	re := regexp.MustCompile(`"([^"]*)"`)

	for _, line := range strings.Split(string(out), "\n") {
		fields := re.FindAllStringSubmatch(line, -1)
		if len(fields) < 4 {
			continue
		}
		class := fields[1][1]
		if !strings.HasPrefix(class, "VGA") && !strings.HasPrefix(class, "3D") && !strings.HasPrefix(class, "Display") {
			continue
		}

		myGPU := openuem_nats.GraphicsCard{
			Vendor: fields[2][1],
			Model:  fields[3][1],
		}

		// Device names often include vendor prefixes or revision info in square brackets, keep as reported
		r.GraphicsCards = append(r.GraphicsCards, myGPU)
	}

	log.Printf("[INFO]: graphics cards information has been retrieved using lspci")
	return nil
}
