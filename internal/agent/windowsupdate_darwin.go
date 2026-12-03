//go:build darwin

package agent

import (
	"fmt"
	"log"

	"github.com/nats-io/nats.go"
)

func (a *Agent) WindowsUpdateScanSubscribe() error {
	_, err := a.NATSConnection.QueueSubscribe("agent.wu_scan."+a.Config.UUID, "openuem-agent-management", func(msg *nats.Msg) {
		if err := msg.Respond([]byte("error: Windows Update is only supported on Windows endpoints")); err != nil {
			log.Printf("[ERROR]: could not respond to scan request, reason: %v\n", err)
		}
	})
	if err != nil {
		return fmt.Errorf("[ERROR]: could not subscribe to Windows Update scan, reason: %v", err)
	}
	return nil
}

func (a *Agent) WindowsUpdateInstallSubscribe() error {
	_, err := a.NATSConnection.QueueSubscribe("agent.wu_install."+a.Config.UUID, "openuem-agent-management", func(msg *nats.Msg) {
		if err := msg.Respond([]byte("error: Windows Update is only supported on Windows endpoints")); err != nil {
			log.Printf("[ERROR]: could not respond to install request, reason: %v\n", err)
		}
	})
	if err != nil {
		return fmt.Errorf("[ERROR]: could not subscribe to Windows Update install, reason: %v", err)
	}
	return nil
}
