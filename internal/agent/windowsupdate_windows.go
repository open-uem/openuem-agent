//go:build windows

package agent

import (
	"encoding/json"
	"fmt"
	"log"
	"sync/atomic"

	"github.com/nats-io/nats.go"
	openuem_nats "github.com/open-uem/nats"
)

var wuInstallRunning atomic.Bool

func (a *Agent) WindowsUpdateScanSubscribe() error {
	_, err := a.NATSConnection.QueueSubscribe("agent.wu_scan."+a.Config.UUID, "openuem-agent-management", func(msg *nats.Msg) {
		log.Println("[INFO]: Windows Update scan request received")

		if err := msg.Respond([]byte("scan started")); err != nil {
			log.Printf("[ERROR]: could not respond to scan request, reason: %v\n", err)
		}

		go func() {
			// A full report already performs an online Windows Update scan while
			// enumerating pending updates, so refreshing the report is all we need
			r := a.RunReport()
			if r == nil {
				return
			}
			if err := a.SendReport(r); err != nil {
				log.Printf("[ERROR]: report could not be sent to NATS server after scan request, reason: %s\n", err.Error())
			}
		}()
	})

	if err != nil {
		return fmt.Errorf("[ERROR]: could not subscribe to Windows Update scan, reason: %v", err)
	}
	return nil
}

func (a *Agent) WindowsUpdateInstallSubscribe() error {
	_, err := a.NATSConnection.QueueSubscribe("agent.wu_install."+a.Config.UUID, "openuem-agent-management", func(msg *nats.Msg) {
		log.Println("[INFO]: Windows Update install request received")

		action := openuem_nats.WindowsUpdateInstallAction{}
		if err := json.Unmarshal(msg.Data, &action); err != nil {
			log.Printf("[ERROR]: could not unmarshal Windows Update install action, reason: %v\n", err)
			if respErr := msg.Respond([]byte(fmt.Sprintf("error: %v", err))); respErr != nil {
				log.Printf("[ERROR]: could not respond to install request, reason: %v\n", respErr)
			}
			return
		}

		if !wuInstallRunning.CompareAndSwap(false, true) {
			if err := msg.Respond([]byte("error: another installation is already in progress")); err != nil {
				log.Printf("[ERROR]: could not respond to install request, reason: %v\n", err)
			}
			return
		}

		if err := msg.Respond([]byte("installation started")); err != nil {
			log.Printf("[ERROR]: could not respond to install request, reason: %v\n", err)
		}

		go func() {
			defer wuInstallRunning.Store(false)

			report := openuem_nats.WindowsUpdateInstallReport{
				AgentID: a.Config.UUID,
			}

			results, rebootRequired, err := installWindowsUpdates(action.UpdateIDs, a.Config.Debug)
			report.Results = results
			report.RebootRequired = rebootRequired
			if err != nil {
				report.Failed = true
				report.Info = err.Error()
				log.Printf("[ERROR]: Windows Update installation failed, reason: %v\n", err)
			} else {
				log.Printf("[INFO]: Windows Update installation finished, %d update(s) processed, reboot required: %v\n", len(results), rebootRequired)
			}

			data, err := json.Marshal(report)
			if err != nil {
				log.Printf("[ERROR]: could not marshal Windows Update install report, reason: %v\n", err)
				return
			}

			if err := a.NATSConnection.Publish("wuinstallresult", data); err != nil {
				log.Printf("[ERROR]: could not publish Windows Update install report, reason: %v\n", err)
			}

			// Send a fresh report so pending updates and the reboot required flag are updated
			r := a.RunReport()
			if r == nil {
				return
			}
			if err := a.SendReport(r); err != nil {
				log.Printf("[ERROR]: report could not be sent to NATS server after installation, reason: %s\n", err.Error())
			}
		}()
	})

	if err != nil {
		return fmt.Errorf("[ERROR]: could not subscribe to Windows Update install, reason: %v", err)
	}
	return nil
}
