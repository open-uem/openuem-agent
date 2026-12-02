//go:build windows

package agent

import (
	"bytes"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dgraph-io/badger/v4"
	"github.com/go-co-op/gocron/v2"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	openuem_nats "github.com/open-uem/nats"
	"github.com/open-uem/openuem-agent/internal/agent/dsc"
	"github.com/open-uem/openuem-agent/internal/commands/deploy"
	rd "github.com/open-uem/openuem-agent/internal/commands/remote-desktop"
	"github.com/open-uem/openuem-agent/internal/commands/report"
	"github.com/open-uem/openuem-agent/internal/commands/sftp"
	openuem_utils "github.com/open-uem/utils"
	"github.com/open-uem/wingetcfg/wingetcfg"
	"gopkg.in/yaml.v3"
)

func (a *Agent) Start() {

	log.Println("[INFO]: agent has been started!")

	// Log agent associated user
	currentUser, err := user.Current()
	if err != nil {
		log.Printf("[ERROR]: %v", err)
	}
	log.Printf("[INFO]: agent is run as %s", currentUser.Username)

	a.Config.ExecuteTaskEveryXMinutes = SCHEDULETIME_5MIN
	if err := a.Config.WriteConfig(); err != nil {
		log.Fatalf("[FATAL]: could not write agent config: %v", err)
	}

	// Agent started so reset restart required flag
	if err := a.Config.ResetRestartRequiredFlag(); err != nil {
		log.Fatalf("[FATAL]: could not reset restart required flag, reason: %v", err)
	}

	// Start task scheduler
	a.TaskScheduler.Start()
	log.Println("[INFO]: task scheduler has started!")

	// Start BadgerDB KV and SFTP server only if port is set
	if a.Config.SFTPPort != "" && !a.Config.SFTPDisabled {
		cwd, err := Getwd()
		if err != nil {
			log.Println("[ERROR]: could not get working directory")
			return
		}

		badgerPath := filepath.Join(cwd, "badgerdb")
		if err := os.RemoveAll(badgerPath); err != nil {
			log.Println("[ERROR]: could not remove badgerdb directory")
			return
		}

		if err := os.MkdirAll(badgerPath, 0660); err != nil {
			log.Println("[ERROR]: could not recreate badgerdb directory")
			return
		}

		a.BadgerDB, err = badger.Open(badger.DefaultOptions(filepath.Join(cwd, "badgerdb")))
		if err != nil {
			log.Printf("[ERROR]: %v", err)
		}

		go func() {
			a.SFTPServer = sftp.New()
			err = a.SFTPServer.Serve(":"+a.Config.SFTPPort, a.SFTPCert, a.CACert, a.BadgerDB)
			if err != nil {
				log.Printf("[ERROR]: %v", err)
			}
			log.Println("[INFO]: SFTP server has started!")
		}()
	} else {
		log.Println("[INFO]: SFTP port is not set so SFTP server is not started!")
	}

	// Try to connect to NATS server and start a reconnect job if failed
	a.NATSConnection, err = openuem_nats.ConnectWithNATS(a.Config.NATSServers, a.Config.AgentCert, a.Config.AgentKey, a.Config.CACert, a.Config.WebSocketPort)
	if err != nil {
		log.Printf("[ERROR]: %v", err)
		a.startNATSConnectJob()
		return
	}
	a.SubscribeToNATSSubjects()

	// Run report for the first time after start if agent is enabled
	if a.Config.Enabled {
		r := a.RunReport()
		if r == nil {
			return
		}

		// Send first report to NATS
		if err := a.SendReport(r); err != nil {
			a.Config.ExecuteTaskEveryXMinutes = SCHEDULETIME_5MIN // Try to send it again in 5 minutes
			log.Printf("[ERROR]: report could not be send to NATS server!, reason: %s\n", err.Error())
		} else {
			// Get remote config
			if err := a.GetRemoteConfig(); err != nil {
				log.Printf("[ERROR]: could not get remote config %v", err)
			}
			log.Println("[INFO]: remote config requested")

			// Start scheduled report job with default frequency
			a.Config.ExecuteTaskEveryXMinutes = a.Config.DefaultFrequency
		}

		if err := a.Config.WriteConfig(); err != nil {
			log.Fatalf("[FATAL]: could not write agent config: %v", err)
		}

		a.startReportJob()
	}

	// Start other jobs associated
	a.startPendingACKJob()
	a.startCheckForWinGetProfilesJob()
}

func (a *Agent) startNATSConnectJob() error {
	var err error

	if a.Config.ExecuteTaskEveryXMinutes == 0 {
		a.Config.ExecuteTaskEveryXMinutes = SCHEDULETIME_5MIN
	}

	// Create task for running the agent
	a.NATSConnectJob, err = a.TaskScheduler.NewJob(
		gocron.DurationJob(
			time.Duration(time.Duration(a.Config.ExecuteTaskEveryXMinutes)*time.Minute),
		),
		gocron.NewTask(
			func() {
				a.NATSConnection, err = openuem_nats.ConnectWithNATS(a.Config.NATSServers, a.Config.AgentCert, a.Config.AgentKey, a.Config.CACert, a.Config.WebSocketPort)
				if err != nil {
					return
				}

				// We have connected
				a.TaskScheduler.RemoveJob(a.NATSConnectJob.ID())
				a.SubscribeToNATSSubjects()

				// Start the rest of tasks
				a.startReportJob()
				a.startPendingACKJob()
				a.startCheckForWinGetProfilesJob()
			},
		),
	)
	if err != nil {
		log.Fatalf("[FATAL]: could not start the NATS connect job: %v", err)
		return err
	}
	log.Printf("[INFO]: new NATS connect job has been scheduled every %d minutes", a.Config.ExecuteTaskEveryXMinutes)
	return nil
}

func (a *Agent) StartRemoteDesktopSubscribe() error {
	_, err := a.NATSConnection.QueueSubscribe("agent.startvnc."+a.Config.UUID, "openuem-agent-management", func(msg *nats.Msg) {

		loggedOnUser, err := report.GetLoggedOnUsername()
		if err != nil {
			log.Println("[ERROR]: could not get logged on username")
			return
		}

		sid, err := report.GetSID(loggedOnUser)
		if err != nil {
			log.Println("[ERROR]: could not get SID for logged on user")
			return
		}

		// Instantiate new remote desktop service, but first try to check if certificates are there
		a.GetServerCertificate()
		if a.ServerCertPath == "" || a.ServerKeyPath == "" {
			log.Println("[ERROR]: Remote Desktop requires a server certificate that it's not ready")
			return
		}

		v, err := rd.New(a.ServerCertPath, a.ServerKeyPath, sid, a.Config.VNCProxyPort)
		if err != nil {
			log.Println("[ERROR]: could not get a Remote Desktop service")
			return
		}

		// Unmarshal data
		var rdConn openuem_nats.VNCConnection
		if err := json.Unmarshal(msg.Data, &rdConn); err != nil {
			log.Println("[ERROR]: could not unmarshall Remote Desktop connection")
			return
		}

		// Start Remote Desktop server
		a.RemoteDesktop = v
		v.Start(rdConn.PIN, rdConn.NotifyUser)

		if err := msg.Respond([]byte("Remote Desktop service started!")); err != nil {
			log.Printf("[ERROR]: could not respond to agent start remote desktop message, reason: %v\n", err)
		}
	})

	if err != nil {
		return fmt.Errorf("[ERROR]: could not subscribe to agent start remote desktop, reason: %v", err)
	}
	return nil
}

func (a *Agent) RebootSubscribe() error {
	_, err := a.NATSConnection.QueueSubscribe("agent.reboot."+a.Config.UUID, "openuem-agent-management", func(msg *nats.Msg) {
		log.Println("[INFO]: reboot request received")
		if err := msg.Respond([]byte("Reboot!")); err != nil {
			log.Printf("[ERROR]: could not respond to agent reboot message, reason: %v\n", err)
		}

		action := openuem_nats.RebootOrRestart{}
		if err := json.Unmarshal(msg.Data, &action); err != nil {
			log.Printf("[ERROR]: could not unmarshal to agent reboot message, reason: %v\n", err)
			return
		}

		when := int(time.Until(action.Date).Seconds())
		if when > 0 {
			if err := exec.Command("cmd", "/C", "shutdown", "/r", "/t", strconv.Itoa(when)).Run(); err != nil {
				fmt.Printf("[ERROR]: could not initiate power off, reason: %v", err)
			}
		} else {
			if err := exec.Command("cmd", "/C", "shutdown", "/r").Run(); err != nil {
				fmt.Printf("[ERROR]: could not initiate power off, reason: %v", err)
			}
		}
	})

	if err != nil {
		return fmt.Errorf("[ERROR]: could not subscribe to agent reboot, reason: %v", err)
	}
	return nil
}

func (a *Agent) PowerOffSubscribe() error {
	_, err := a.NATSConnection.QueueSubscribe("agent.poweroff."+a.Config.UUID, "openuem-agent-management", func(msg *nats.Msg) {
		log.Println("[INFO]: power off request received")
		if err := msg.Respond([]byte("Power Off!")); err != nil {
			log.Printf("[ERROR]: could not respond to agent power off message, reason: %v\n", err)
			return
		}

		action := openuem_nats.RebootOrRestart{}
		if err := json.Unmarshal(msg.Data, &action); err != nil {
			log.Printf("[ERROR]: could not unmarshal to agent power off message, reason: %v\n", err)
			return
		}

		when := int(time.Until(action.Date).Seconds())
		if when > 0 {
			if err := exec.Command("cmd", "/C", "shutdown", "/s", "/t", strconv.Itoa(when)).Run(); err != nil {
				log.Printf("[ERROR]: could not initiate power off, reason: %v", err)
			}
		} else {
			if err := exec.Command("cmd", "/C", "shutdown", "/s").Run(); err != nil {
				log.Printf("[ERROR]: could not initiate shutdown, reason: %v", err)
			}
		}
	})

	if err != nil {
		return fmt.Errorf("[ERROR]: could not subscribe to agent power off, reason: %v", err)
	}
	return nil
}

func (a *Agent) startCheckForWinGetProfilesJob() error {
	var err error
	// Create task for running the agent

	if a.Config.WingetConfigureFrequency == 0 {
		a.Config.WingetConfigureFrequency = SCHEDULETIME_30MIN
	}

	a.WingetConfigureJob, err = a.TaskScheduler.NewJob(
		gocron.DurationJob(
			time.Duration(a.Config.WingetConfigureFrequency)*time.Minute,
		),
		gocron.NewTask(a.GetWingetConfigureProfiles),
	)
	if err != nil {
		log.Fatalf("[FATAL]: could not start the check for WinGet profiles job, reason: %v", err)
		return err
	}
	log.Printf("[INFO]: new check for WinGet profiles job has been scheduled every %d minutes", a.Config.WingetConfigureFrequency)
	return nil
}

func (a *Agent) GetWingetConfigureProfiles() {
	if a.Config.Debug {
		log.Println("[DEBUG]: running task WinGet profiles job")
	}

	profileRequest := openuem_nats.CfgProfiles{
		AgentID: a.Config.UUID,
	}

	if a.Config.Debug {
		log.Println("[DEBUG]: going to send a wingetcfg.profile request")
	}

	data, err := json.Marshal(profileRequest)
	if err != nil {
		log.Printf("[ERROR]: could not marshal profile request, reason: %v", err)
	}

	if a.Config.Debug {
		log.Println("[DEBUG]: wingetcfg.profile sending request")
	}

	msg, err := a.NATSConnection.Request("wingetcfg.profiles", data, 5*time.Minute)
	if err != nil {
		log.Printf("[ERROR]: could not send request to agent worker, reason: %v", err)
		if err := a.Config.SetRestartRequiredFlag(); err != nil {
			log.Printf("[ERROR]: could not set restart required flag, reason: %v\n", err)
		}
		return
	}

	a.ProcessProfileResponse(msg, false)
}

func (a *Agent) ProcessProfileResponse(msg *nats.Msg, force bool) {
	if msg == nil {
		log.Println("[ERROR]: no profile response received from agent worker")
		return
	}

	profiles := []openuem_nats.ProfileConfig{}

	if a.Config.Debug {
		log.Println("[DEBUG]: wingetcfg.profile request sent")
		if msg.Data != nil {
			log.Println("[DEBUG]: received wingetcfg.profile response")
		}
	}

	if err := yaml.Unmarshal(msg.Data, &profiles); err != nil {
		log.Printf("[ERROR]: could not unmarshal profiles response from agent worker, reason: %v", err)
	}

	if a.Config.Debug {
		log.Println("[DEBUG]: wingetcfg.profile response unmarshalled")
	}

	for _, p := range profiles {
		profileReport := openuem_nats.ProfileReport{
			AgentID:   a.Config.UUID,
			ProfileID: p.ProfileID,
			Success:   true,
		}

		if a.Config.Debug {
			log.Println("[DEBUG]: wingetcfg.profile to be unmarshalled")
		}

		cfg, err := yaml.Marshal(p.WinGetConfig)
		if err != nil {
			log.Printf("[ERROR]: could not marshal YAML file with winget configuration, reason: %v", err)
			continue
		}

		if a.Config.Debug {
			log.Println("[DEBUG]: we're going to apply the configuration")
		}

		// Read task control file
		cwd, err := openuem_utils.GetWd()
		if err != nil {
			log.Printf("[ERROR]: could not get working directory, reason %v", err)
			return
		}
		taskControlPath := filepath.Join(cwd, "powershell", "tasks.json")
		taskControl, err := dsc.ReadTaskControlFile(taskControlPath)

		if err != nil {
			log.Printf("[ERROR]: tasks control file is not available, reason %v", err)
			return
		}

		errData := ""

		taskReports, err := a.ApplyConfiguration(p.ProfileID, cfg, p.Exclusions, p.Deployments, taskControl, taskControlPath, force)
		if err != nil {
			log.Println("[ERROR]: could not apply profile")
			profileReport.Error = err.Error()
		}

		profileReport.Tasks = taskReports
		for _, t := range taskReports {
			if t.Failed {
				profileReport.Success = false
				break
			}
		}

		// Netbird tasks
		if len(p.NetBirdConfig) > 0 {
			tasks, err := a.ApplyNetBirdConfiguration(p, taskControl, taskControlPath)
			if err != nil {
				log.Println("[ERROR]: could not apply Netbird configuration file")

				if errData != "" {
					errData = strings.Join([]string{errData, err.Error()}, ",")
				} else {
					errData = err.Error()
				}
			}
			profileReport.Error = errData

			for _, t := range tasks {
				if t.Failed {
					profileReport.Success = false
					break
				}
			}

			profileReport.Tasks = append(profileReport.Tasks, tasks...)
		}

		// Report if application was successful or not
		if err := a.SendProfileReport(&profileReport); err != nil {
			log.Println("[ERROR]: could not report if profile was applied succesfully or no")
		}
	}

}

func (a *Agent) ApplyConfiguration(profileID int, config []byte, exclusions, deployments []string, taskControl *dsc.TaskControl, taskControlPath string, force bool) ([]openuem_nats.TaskReport, error) {
	var cfg wingetcfg.WinGetCfg

	// Unmarshall profile
	if err := yaml.Unmarshal(config, &cfg); err != nil {
		return nil, err
	}

	ID := strconv.Itoa(profileID)
	if taskControl.ProfilesRunning == nil {
		taskControl.ProfilesRunning = map[string]time.Time{
			ID: time.Now(),
		}
	} else {
		when, ok := taskControl.ProfilesRunning[ID]
		if !ok {
			taskControl.ProfilesRunning[ID] = time.Now()
		} else {
			// Clear stalled profile for more than 24 hours
			if time.Now().After(when.Add(24 * time.Hour)) {
				log.Printf("[INFO]: found previous task %s that hasn't be re-run for more than 24 hours", ID)
				taskControl.ProfilesRunning[ID] = time.Now()
			} else {
				log.Printf("[INFO]: previous profile %s is marked as running, not relaunching, ", ID)
				return nil, nil
			}
		}
	}
	if err := dsc.SaveTaskControl(taskControlPath, taskControl); err != nil {
		log.Printf("[ERROR]: could not save new profile %s running, reason: %v", ID, err)
		return nil, err
	}

	defer func() {
		delete(taskControl.ProfilesRunning, ID)
		if err := dsc.SaveTaskControl(taskControlPath, taskControl); err != nil {
			log.Printf("[ERROR]: could not remove profile %s from running, reason: %v", ID, err)
			return
		}
	}()

	// Run tasks defined in the profile and report if profile was applied successfully
	return a.RunTasks(cfg, profileID, taskControlPath, taskControl, force)
}

func (a *Agent) CheckIfCfgPackagesInstalled(cfg wingetcfg.WinGetCfg, installed string) {
	for _, r := range cfg.Properties.Resources {
		if r.Resource == wingetcfg.WinGetPackageResource {
			packageID := r.Settings["id"].(string)
			packageName := r.Directives.Description
			if r.Settings["Ensure"].(string) == "Present" {
				if strings.Contains(installed, packageID) {
					if err := a.SendWinGetCfgDeploymentReport(packageID, packageName, "install"); err != nil {
						log.Printf("[ERROR]: could not send WinGetCfg deployment report, reason: %v", err)
						continue
					}
				}
			} else {
				if !strings.Contains(installed, packageID) {
					if err := a.SendWinGetCfgDeploymentReport(packageID, packageName, "uninstall"); err != nil {
						log.Printf("[ERROR]: could not send WinGetCfg deployment report, reason: %v", err)
						continue
					}
				}
			}
		}
	}
}

func (a *Agent) SendWinGetCfgDeploymentReport(packageID, packageName, action string) error {
	// Notify, OpenUEM that a new package has been deployed
	deployment := openuem_nats.DeployAction{
		AgentId:     a.Config.UUID,
		PackageId:   packageID,
		PackageName: packageName,
		When:        time.Now(),
		Action:      action,
	}

	data, err := json.Marshal(deployment)
	if err != nil {
		return err
	}

	if _, err := a.NATSConnection.Request("wingetcfg.deploy", data, 2*time.Minute); err != nil {
		return err
	}

	return nil
}

func (a *Agent) SendWinGetCfgExcludedPackage(packageIDs []string) {
	for _, id := range packageIDs {
		deployment := openuem_nats.DeployAction{
			AgentId:   a.Config.UUID,
			PackageId: id,
		}

		data, err := json.Marshal(deployment)
		if err != nil {
			log.Printf("[ERROR]: could not marshal package exclude for package %s and agent %s", id, a.Config.UUID)
			return
		}

		if _, err := a.NATSConnection.Request("wingetcfg.exclude", data, 2*time.Minute); err != nil {
			log.Printf("[ERROR]: could not send package exclude for package %s and agent %s", id, a.Config.UUID)
		}
	}
}

func (a *Agent) RescheduleWingetConfigureTask() {
	a.TaskScheduler.RemoveJob(a.WingetConfigureJob.ID())
	a.startCheckForWinGetProfilesJob()
}

func (a *Agent) NewConfigSubscribe() error {
	_, err := a.NATSConnection.Subscribe("agent.newconfig", func(msg *nats.Msg) {

		config := openuem_nats.Config{}
		err := json.Unmarshal(msg.Data, &config)
		if err != nil {
			log.Printf("[ERROR]: could not get new config to apply, reason: %v\n", err)
			return
		}

		a.Config.DefaultFrequency = config.AgentFrequency

		if a.Config.SFTPDisabled != config.SFTPDisabled {
			if err := a.Config.SetRestartRequiredFlag(); err != nil {
				log.Printf("[ERROR]: could not set restart required flag, reason: %v\n", err)
				return
			}
		}
		a.Config.SFTPDisabled = config.SFTPDisabled

		a.Config.RemoteAssistanceDisabled = config.RemoteAssistanceDisabled

		// Should we re-schedule agent report?
		if a.Config.ExecuteTaskEveryXMinutes != SCHEDULETIME_5MIN {
			a.Config.ExecuteTaskEveryXMinutes = a.Config.DefaultFrequency
			a.RescheduleReportRunTask()
		}

		// Should we re-schedule winget configure task?
		if config.WinGetFrequency != 0 {
			a.Config.WingetConfigureFrequency = config.WinGetFrequency
			a.RescheduleWingetConfigureTask()
		}

		if err := a.Config.WriteConfig(); err != nil {
			log.Fatalf("[FATAL]: could not write agent config: %v", err)
		}
		log.Println("[INFO]: new config has been set from console")
	})

	if err != nil {
		return fmt.Errorf("[ERROR]: could not subscribe to agent uninstall package, reason: %v", err)
	}
	return nil
}

func (a *Agent) AgentCertificateHandler(msg jetstream.Msg) {

	data := openuem_nats.AgentCertificateData{}

	if err := json.Unmarshal(msg.Data(), &data); err != nil {
		log.Printf("[ERROR]: could not unmarshal agent certificate data, reason: %v\n", err)
		if err := msg.Ack(); err != nil {
			log.Printf("[ERROR]: could not ACK message, reason: %v", err)
		}
		return
	}

	wd, err := openuem_utils.GetWd()
	if err != nil {
		log.Printf("[ERROR]: could not get working directory, reason: %v\n", err)
		if err := msg.Ack(); err != nil {
			log.Printf("[ERROR]: could not ACK message, reason: %v", err)
		}
		return
	}

	if err := os.MkdirAll(filepath.Join(wd, "certificates"), 0660); err != nil {
		log.Printf("[ERROR]: could not create certificates folder, reason: %v\n", err)
		if err := msg.Ack(); err != nil {
			log.Printf("[ERROR]: could not ACK message, reason: %v", err)
		}
		return
	}

	keyPath := filepath.Join(wd, "certificates", "server.key")

	privateKey, err := x509.ParsePKCS1PrivateKey(data.PrivateKeyBytes)
	if err != nil {
		log.Printf("[ERROR]: could not get private key, reason: %v\n", err)
		if err := msg.Ack(); err != nil {
			log.Printf("[ERROR]: could not ACK message, reason: %v", err)
		}
		return
	}

	err = openuem_utils.SavePrivateKey(privateKey, keyPath)
	if err != nil {
		log.Printf("[ERROR]: could not save agent private key, reason: %v\n", err)
		if err := msg.Ack(); err != nil {
			log.Printf("[ERROR]: could not ACK message, reason: %v", err)
		}
		return
	}
	log.Printf("[INFO]: Agent private key saved in %s", keyPath)

	certPath := filepath.Join(wd, "certificates", "server.cer")
	err = openuem_utils.SaveCertificate(data.CertBytes, certPath)
	if err != nil {
		log.Printf("[ERROR]: could not save agent certificate, reason: %v\n", err)
		if err := msg.Ack(); err != nil {
			log.Printf("[ERROR]: could not ACK message, reason: %v", err)
		}
		return
	}
	log.Printf("[INFO]: Agent certificate saved in %s", keyPath)

	if err := msg.Ack(); err != nil {
		log.Printf("[ERROR]: could not ACK message, reason: %v", err)
	}

	// Finally run a new report to inform that the certificate is ready
	r := a.RunReport()
	if r == nil {
		return
	}
}

func (a *Agent) GetServerCertificate() {

	cwd, err := openuem_utils.GetWd()
	if err != nil {
		log.Println("[ERROR]: could not get current working directory")
	}
	serverCertPath := filepath.Join(cwd, "certificates", "server.cer")
	_, err = openuem_utils.ReadPEMCertificate(serverCertPath)
	if err != nil {
		log.Printf("[ERROR]: could not read server certificate")
	} else {
		a.ServerCertPath = serverCertPath
	}

	serverKeyPath := filepath.Join(cwd, "certificates", "server.key")
	_, err = openuem_utils.ReadPEMPrivateKey(serverKeyPath)
	if err != nil {
		log.Printf("[ERROR]: could not read server private key")
	} else {
		a.ServerKeyPath = serverKeyPath
	}
}

// findPwshExecutable locates PowerShell 7+ (pwsh.exe). It checks PATH first, then the
// classic MSI install location, then the MSIX/winget install location (a version-numbered
// WindowsApps folder), since App Execution Alias stubs under a different user's PATH aren't
// reliably resolvable from a service running as LocalSystem.
func findPwshExecutable() (string, bool) {
	if path, err := exec.LookPath("pwsh.exe"); err == nil {
		return path, true
	}

	path := filepath.Join(os.Getenv("ProgramFiles"), "PowerShell", "7", "pwsh.exe")
	if _, err := os.Stat(path); err == nil {
		return path, true
	}

	matches, _ := filepath.Glob(filepath.Join(os.Getenv("ProgramFiles"), "WindowsApps", "Microsoft.PowerShell_*", "pwsh.exe"))
	if len(matches) > 0 {
		return matches[0], true
	}

	return "", false
}

// resolvePowerShellExecutable turns a task's requested engine ("powershell", "pwsh",
// "auto" or "") into the executable to run. It returns an error only when "pwsh" was
// requested explicitly but PowerShell 7+ is not installed on this endpoint.
func resolvePowerShellExecutable(engine string) (string, error) {
	switch engine {
	case "pwsh":
		if path, ok := findPwshExecutable(); ok {
			return path, nil
		}
		return "", errors.New("PowerShell 7+ was requested but pwsh.exe was not found on this endpoint")
	case "auto":
		if path, ok := findPwshExecutable(); ok {
			return path, nil
		}
		return "PowerShell", nil
	default:
		return "PowerShell", nil
	}
}

func (a *Agent) ExecutePowerShellScript(script string, engine string) (string, string, error) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	if script != "" {
		executable, err := resolvePowerShellExecutable(engine)
		if err != nil {
			return "", err.Error(), nil
		}

		file, err := os.CreateTemp(os.TempDir(), "*.ps1")
		if err != nil {
			log.Printf("[ERROR]: could not create temp ps1 file, reason: %v", err)
			return "", "", fmt.Errorf("could not create temp ps1 file, reason: %v", err)
		} else {
			defer func() {
				if err := file.Close(); err != nil {
					// file may have been closed earlier
				}
			}()
			if _, err := file.Write([]byte(script)); err != nil {
				log.Printf("[ERROR]: could not execute write on temp ps1 file, reason: %v", err)
				return "", "", fmt.Errorf("could not execute write on temp ps1 file, reason: %v", err)
			}
			if err := file.Close(); err != nil {
				log.Printf("[ERROR]: could not close temp ps1 file, reason: %v", err)
				return "", "", fmt.Errorf("could not close temp ps1 file, reason: %v", err)
			}

			// Execute script, bypassing the execution policy for this invocation only.
			// NO_COLOR disables PowerShell 7+'s ANSI-colored table output, which would
			// otherwise leak raw escape sequences into the captured stdout/stderr text.
			cmd := exec.Command(executable, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", file.Name())
			cmd.Env = append(os.Environ(), "NO_COLOR=1")
			cmd.Stderr = &stderr
			cmd.Stdout = &stdout
			if err := cmd.Run(); err != nil {
				log.Printf("[ERROR]: could not execute powershell script, reason: %v", err)
				return "", "", fmt.Errorf("could not execute powershell script, reason: %v", err)
			}

			if a.Config.Debug {
				log.Printf("[DEBUG]: a script should have run: %s -File %s", executable, file.Name())
			}

			if err := os.Remove(file.Name()); err != nil {
				log.Printf("[ERROR]: could not remove temp ps1 file, reason: %v", err)
			}

			return stdout.String(), stderr.String(), nil
		}
	}

	return "", "", nil
}

func (a *Agent) RunTasks(cfg wingetcfg.WinGetCfg, profileID int, taskControlPath string, taskControl *dsc.TaskControl, force bool) ([]openuem_nats.TaskReport, error) {
	taskReports := []openuem_nats.TaskReport{}

	for _, resource := range cfg.Properties.Resources {
		switch resource.Resource {
		case wingetcfg.OpenUEMPowershell:
			taskReport, err := a.PowershellTask(resource, taskControlPath, taskControl, force)
			if err != nil {
				return nil, err
			}

			if taskReport != nil {
				taskReports = append(taskReports, *taskReport)
			}
		case wingetcfg.WinGetLocalGroupResource:
			taskReport, err := a.LocalGroupTask(resource, taskControlPath, taskControl, force)
			if err != nil {
				return nil, err
			}
			if taskReport != nil {
				taskReports = append(taskReports, *taskReport)
			}
		case wingetcfg.WinGetLocalUserResource:
			taskReport, err := a.LocalUserTask(resource, taskControlPath, taskControl, force)
			if err != nil {
				return nil, err
			}

			if taskReport != nil {
				taskReports = append(taskReports, *taskReport)
			}
		case wingetcfg.WinGetMSIPackageResource:
			taskReport, err := a.MSIPackageTask(resource, taskControlPath, taskControl, force)
			if err != nil {
				return nil, err
			}

			if taskReport != nil {
				taskReports = append(taskReports, *taskReport)
			}
		case wingetcfg.WinGetPackageResource:
			taskReport, err := a.PackageManagementTask(resource, taskControlPath, taskControl, force)
			if err != nil {
				return nil, err
			}

			if taskReport != nil {
				taskReports = append(taskReports, *taskReport)
			}
		case wingetcfg.WinGetRegistryResource:
			taskReport, err := a.RegistryTask(resource, taskControlPath, taskControl, force)
			if err != nil {
				return nil, err
			}

			if taskReport != nil {
				taskReports = append(taskReports, *taskReport)
			}
		}
	}

	return taskReports, nil
}

func (a *Agent) PackageManagementTask(r *wingetcfg.WinGetResource, taskControlPath string, t *dsc.TaskControl, force bool) (*openuem_nats.TaskReport, error) {
	packageName := r.Directives.Description

	ensure, err := getEnsureKey(r)
	if err != nil {
		return nil, err
	}

	key, ok := r.Settings["id"]
	if !ok {
		return nil, errors.New("could not find the id key for a package management task")
	}
	packageID := key.(string)

	version := ""
	key, ok = r.Settings["version"]
	if ok {
		version = key.(string)
	}

	keepUpdated := false
	key, ok = r.Settings["uselatest"]
	if ok {
		keepUpdated = key.(bool)
	}

	action := openuem_nats.DeployAction{
		PackageId:      packageID,
		PackageVersion: version,
	}

	if ensure == "Present" {
		taskAlreadySuccessful := slices.Contains(t.Success, r.ID)

		// if a package has to be kept udpdated but hasn't passed 24 hours since the last execution skip
		if keepUpdated {
			timeExecuted, ok := t.Executed[r.ID]
			if ok {
				hasPassed24h := time.Now().After(timeExecuted.Add(24 * time.Hour))
				if !hasPassed24h {
					return nil, nil
				}
			}
		}

		if !taskAlreadySuccessful || force {
			stdout, stderr, err := deploy.InstallPackage(action, keepUpdated, a.Config.Debug)
			if err != nil {
				return nil, err
			}

			if err := a.SendWinGetCfgDeploymentReport(packageID, packageName, "install"); err != nil {
				log.Printf("[ERROR]: could not send WinGetCfg deployment report, reason: %v", err)
				return nil, err
			}

			// if package must not be kept updated, mark the task as successful
			if !keepUpdated && stderr == "" {
				if err := dsc.SetTaskAsSuccessfull(r.ID, taskControlPath, t); err != nil {
					log.Printf("[INFO]: could not set task to install %s as successful in JSON control file", packageName)
				}
			}

			taskReport := openuem_nats.TaskReport{
				Name:    r.ID,
				StdOut:  stdout,
				StdErr:  stderr,
				Failed:  stderr != "",
				EndTime: time.Now().Local().Format(time.RFC3339Nano),
			}

			return &taskReport, nil
		}
	} else {
		taskAlreadySuccessful := slices.Contains(t.Success, r.ID)

		if !taskAlreadySuccessful || force {
			stdout, stderr, err := deploy.UninstallPackage(action)
			if err != nil {
				return nil, err
			}
			if err := a.SendWinGetCfgDeploymentReport(packageID, packageName, "uninstall"); err != nil {
				log.Printf("[ERROR]: could not send WinGetCfg deployment report, reason: %v", err)
				return nil, err
			}

			if stderr == "" {
				if err := dsc.SetTaskAsSuccessfull(r.ID, taskControlPath, t); err != nil {
					log.Printf("[INFO]: could not set task to uninstall %s as successful in JSON control file", packageName)
				}
			}

			taskReport := openuem_nats.TaskReport{
				Name:    r.ID,
				StdOut:  stdout,
				StdErr:  stderr,
				Failed:  stderr != "",
				EndTime: time.Now().Local().Format(time.RFC3339Nano),
			}

			return &taskReport, nil
		}
	}

	return nil, nil
}

func (a *Agent) RegistryTask(r *wingetcfg.WinGetResource, taskControlPath string, t *dsc.TaskControl, force bool) (*openuem_nats.TaskReport, error) {
	taskReport := openuem_nats.TaskReport{}

	ensure, err := getEnsureKey(r)
	if err != nil {
		return nil, err
	}

	key, err := getStringKey(r, "Key", -1, true)
	if err != nil {
		return nil, err
	}

	forceRegistry, err := getBoolKey(r, "Force", false)
	if err != nil {
		return nil, err
	}

	valueName, err := getStringKey(r, "ValueName", -1, false)
	if err != nil {
		return nil, err
	}

	valueData, err := getStringKey(r, "ValueData", -1, false)
	if err != nil {
		return nil, err
	}

	propertyType, err := getStringKey(r, "ValueType", -1, false)
	if err != nil {
		return nil, err
	}

	hex, err := getBoolKey(r, "Hex", false)
	if err != nil {
		return nil, err
	}

	taskAlreadySuccessful := slices.Contains(t.Success, r.ID)
	if !taskAlreadySuccessful || force {
		if ensure == "Present" {
			if valueName == "" {
				if valueData != "" {
					stdout, stderr, err := dsc.UpdateRegistryKeyDefaultValue(key, valueData)
					if err != nil {
						log.Printf("[ERROR]: could not update registry %s default value, reason: %v", key, err)
						return nil, fmt.Errorf("could not update registry %s default value, reason: %v", key, err)
					}
					log.Printf("[INFO]: registry key default value %s has been updated", key)

					taskReport.Name = r.ID
					taskReport.StdOut = stdout
					taskReport.StdErr = stderr
					taskReport.Failed = stderr != ""
					taskReport.EndTime = time.Now().Local().Format(time.RFC3339Nano)

					if stderr == "" {
						if err := dsc.SetTaskAsSuccessfull(r.ID, taskControlPath, t); err != nil {
							log.Printf("[INFO]: could not set task %s as successful in JSON control file", r.ID)
						}
					}
				} else {
					stdout, stderr, err := dsc.AddRegistryKey(key, forceRegistry)
					if err != nil {
						log.Printf("[ERROR]: could not add registry key %s, reason: %v", key, err)
						return nil, fmt.Errorf("could not add registry key %s, reason: %v", key, err)
					}
					log.Printf("[INFO]: registry key %s has been added", key)

					taskReport.Name = r.ID
					taskReport.StdOut = stdout
					taskReport.StdErr = stderr
					taskReport.Failed = stderr != ""
					taskReport.EndTime = time.Now().Local().Format(time.RFC3339Nano)

					if stderr == "" {
						if err := dsc.SetTaskAsSuccessfull(r.ID, taskControlPath, t); err != nil {
							log.Printf("[INFO]: could not set task %s as successful in JSON control file", r.ID)
						}
					}
				}

			} else {
				if !wingetcfg.IsValidRegistryValueType(propertyType) {
					return nil, fmt.Errorf("could not add registry value key %s, reason: property type %s is not valid", valueName, propertyType)
				}

				stdout, stderr, err := dsc.AddOrEditRegistryValue(key, valueName, propertyType, valueData, hex, force)
				if err != nil {
					log.Printf("[ERROR]: could not add registry value key %s, reason: %v", valueName, err)
					return nil, fmt.Errorf("could not add registry value key %s, reason: %v", valueName, err)
				}

				taskReport.Name = r.ID
				taskReport.StdOut = stdout
				taskReport.StdErr = stderr
				taskReport.Failed = stderr != ""
				taskReport.EndTime = time.Now().Local().Format(time.RFC3339Nano)

				if stderr == "" {
					if err := dsc.SetTaskAsSuccessfull(r.ID, taskControlPath, t); err != nil {
						log.Printf("[INFO]: could not set task %s as successful in JSON control file", r.ID)
					}
				}

				log.Printf("[INFO]: registry key value %s has been added", valueName)
			}

		} else {
			force, err := getBoolKey(r, "Force", false)
			if err != nil {
				return nil, err
			}

			valueName, err := getStringKey(r, "ValueName", -1, false)
			if err != nil {
				return nil, err
			}

			if valueName == "" {
				stdout, stderr, err := dsc.RemoveRegistryKey(key, force)
				if err != nil {
					log.Printf("[ERROR]: could not remove registry key %s, reason: %v", key, err)
					return nil, fmt.Errorf("could not remove registry key %s, reason: %v", key, err)
				}
				log.Printf("[INFO]: registry key %s has been removed", key)

				taskReport.Name = r.ID
				taskReport.StdOut = stdout
				taskReport.StdErr = stderr
				taskReport.Failed = stderr != ""
				taskReport.EndTime = time.Now().Local().Format(time.RFC3339Nano)

				if stderr == "" {
					if err := dsc.SetTaskAsSuccessfull(r.ID, taskControlPath, t); err != nil {
						log.Printf("[INFO]: could not set task %s as successful in JSON control file", r.ID)
					}
				}
			} else {
				stdout, stderr, err := dsc.RemoveRegistryKeyValue(key, valueName)
				if err != nil {
					log.Printf("[ERROR]: could not remove registry key value %s, reason: %v", valueName, err)
					return nil, fmt.Errorf("could not remove registry key value %s, reason: %v", valueName, err)
				}
				log.Printf("[INFO]: registry key value %s has been removed", valueName)

				taskReport.Name = r.ID
				taskReport.StdOut = stdout
				taskReport.StdErr = stderr
				taskReport.Failed = stderr != ""
				taskReport.EndTime = time.Now().Local().Format(time.RFC3339Nano)

				if stderr == "" {
					if err := dsc.SetTaskAsSuccessfull(r.ID, taskControlPath, t); err != nil {
						log.Printf("[INFO]: could not set task %s as successful in JSON control file", r.ID)
					}
				}
			}
		}

		return &taskReport, nil
	}

	return nil, nil
}

func (a *Agent) LocalUserTask(r *wingetcfg.WinGetResource, taskControlPath string, t *dsc.TaskControl, force bool) (*openuem_nats.TaskReport, error) {
	taskReport := openuem_nats.TaskReport{}

	ensure, err := getEnsureKey(r)
	if err != nil {
		return nil, err
	}

	username, err := getStringKey(r, "UserName", 20, true)
	if err != nil {
		return nil, err
	}

	taskAlreadySuccessful := slices.Contains(t.Success, r.ID)

	if !taskAlreadySuccessful || force {

		// Create user
		if ensure == "Present" {

			// Set password if exist
			password, err := getStringKey(r, "Password", -1, false)
			if err != nil {
				return nil, err
			}

			// Options - Comment
			comment, err := getStringKey(r, "Description", 48, false)
			if err != nil {
				return nil, err
			}

			// Options - FullName
			fullName, err := getStringKey(r, "FullName", 48, false)
			if err != nil {
				return nil, err
			}

			// Options - Disabled
			disabled, err := getBoolKey(r, "Disabled", false)
			if err != nil {
				return nil, err
			}

			// Options - Password Change Not Allowed
			passwordChangeNotAllowed, err := getBoolKey(r, "PasswordChangeNotAllowed", false)
			if err != nil {
				return nil, err
			}

			// Options - Password never expires
			passwordNeverExpires, err := getBoolKey(r, "PasswordNeverExpires", false)
			if err != nil {
				return nil, err
			}

			// Options - Force password change at logon
			changePasswordAtLogon, err := getBoolKey(r, "PasswordChangeRequired", false)
			if err != nil {
				return nil, err
			}

			stdout, stderr, err := dsc.CreateLocalUser(username, password, comment, fullName, disabled, passwordChangeNotAllowed, passwordNeverExpires, changePasswordAtLogon)
			if err != nil {
				log.Printf("[ERROR]: could not create the local user, reason: %v", err)
				return nil, fmt.Errorf("could not create the local user, reason: %v", err)
			}

			taskReport.Name = r.ID
			taskReport.StdOut = stdout
			taskReport.StdErr = stderr
			taskReport.Failed = stderr != ""
			taskReport.EndTime = time.Now().Local().String()

			log.Printf("[INFO]: the local user %s has been added", username)

			if stderr == "" {
				if err := dsc.SetTaskAsSuccessfull(r.ID, taskControlPath, t); err != nil {
					log.Printf("[INFO]: could not set task %s as successful in JSON control file", r.ID)
				}
			}

		} else {
			stdout, stderr, err := dsc.DeleteLocalUser(username)
			if err != nil {
				log.Printf("[ERROR]: could not remove the local user, reason: %v", err)
				return nil, fmt.Errorf("could not remove the local user, reason: %v", err)
			}

			taskReport.Name = r.ID
			taskReport.StdOut = stdout
			taskReport.StdErr = stderr
			taskReport.Failed = stderr != ""
			taskReport.EndTime = time.Now().Local().String()

			log.Printf("[INFO]: the local user %s has been deleted", username)

			if stderr == "" {
				if err := dsc.SetTaskAsSuccessfull(r.ID, taskControlPath, t); err != nil {
					log.Printf("[INFO]: could not set task %s as successful in JSON control file", r.ID)
				}
			}
		}

		return &taskReport, nil
	}

	return nil, nil
}

func (a *Agent) LocalGroupTask(r *wingetcfg.WinGetResource, taskControlPath string, t *dsc.TaskControl, force bool) (*openuem_nats.TaskReport, error) {

	ensure, err := getEnsureKey(r)
	if err != nil {
		return nil, err
	}

	groupName, err := getStringKey(r, "GroupName", 64, true)
	if err != nil {
		return nil, err
	}

	description, err := getStringKey(r, "Description", 256, false)
	if err != nil {
		return nil, err
	}

	taskAlreadySuccessful := slices.Contains(t.Success, r.ID)

	if !taskAlreadySuccessful || force {

		if ensure == "Present" {
			members, err := getCommaSeparatedStringKey(r, "Members", false)
			if err != nil {
				return nil, err
			}

			membersToInclude, err := getCommaSeparatedStringKey(r, "MembersToInclude", false)
			if err != nil {
				return nil, err
			}

			membersToExclude, err := getCommaSeparatedStringKey(r, "MembersToExclude", false)
			if err != nil {
				return nil, err
			}

			if members == "" && membersToInclude == "" && membersToExclude == "" {
				stdout, stderr, err := dsc.CreateLocalGroup(groupName, description)

				if err != nil {
					log.Printf("[ERROR]: could not create local group, reason: %v", err)
					return nil, fmt.Errorf("could not create local group, reason: %v", err)
				}

				taskReport := openuem_nats.TaskReport{
					Name:    r.ID,
					StdOut:  stdout,
					StdErr:  stderr,
					Failed:  stderr != "",
					EndTime: time.Now().Local().Format(time.RFC3339Nano),
				}

				log.Printf("[INFO]: the local group %s has been added", groupName)

				if stderr == "" {
					if err := dsc.SetTaskAsSuccessfull(r.ID, taskControlPath, t); err != nil {
						log.Printf("[INFO]: could not set task %s as successful in JSON control file", r.ID)
					}
				}

				return &taskReport, nil
			}

			if members != "" {
				if !dsc.ExistsGroup(groupName) {
					stdout, stderr, err := dsc.CreateLocalGroup(groupName, description)
					if err != nil {
						log.Printf("[ERROR]: could not create local group, reason: %v", err)
						return nil, fmt.Errorf("could not create local group, reason: %v", err)
					}

					taskReport := openuem_nats.TaskReport{
						Name:    r.ID,
						StdOut:  stdout,
						StdErr:  stderr,
						Failed:  stderr != "",
						EndTime: time.Now().Local().Format(time.RFC3339Nano),
					}

					if stderr != "" {
						return &taskReport, nil
					}
					log.Printf("[INFO]: the local group %s has been added", groupName)
				}

				stdout, stderr, err := dsc.AddMembersToLocalGroup(groupName, members)
				if err != nil {
					log.Printf("[ERROR]: could not add members to local group, reason: %v", err)
					return nil, fmt.Errorf("could not add members to local group, reason: %v", err)
				}
				log.Printf("[INFO]: members have been added to local group %s", groupName)

				taskReport := openuem_nats.TaskReport{
					Name:    r.ID,
					StdOut:  stdout,
					StdErr:  stderr,
					Failed:  stderr != "",
					EndTime: time.Now().Local().Format(time.RFC3339Nano),
				}

				if stderr == "" {
					if err := dsc.SetTaskAsSuccessfull(r.ID, taskControlPath, t); err != nil {
						log.Printf("[INFO]: could not set task %s as successful in JSON control file", r.ID)
					}
				}

				return &taskReport, nil
			}

			if membersToInclude != "" {

				stdout, stderr, err := dsc.AddMembersToLocalGroup(groupName, membersToInclude)
				if err != nil {
					log.Println("stad", stdout, stderr)
					log.Printf("[ERROR]: could not add members to local group, reason: %v", err)
					return nil, fmt.Errorf("could not add members to local group, reason: %v", err)
				}

				taskReport := openuem_nats.TaskReport{
					Name:    r.ID,
					StdOut:  stdout,
					StdErr:  stderr,
					Failed:  stderr != "",
					EndTime: time.Now().Local().Format(time.RFC3339Nano),
				}

				if stderr != "" {
					return &taskReport, nil
				}

				log.Printf("[INFO]: members have been added to local group %s", groupName)

				if stderr == "" {
					if err := dsc.SetTaskAsSuccessfull(r.ID, taskControlPath, t); err != nil {
						log.Printf("[INFO]: could not set task %s as successful in JSON control file", r.ID)
					}
				}

				return &taskReport, nil
			}

			if membersToExclude != "" {

				stdout, stderr, err := dsc.RemoveMembersFromLocalGroup(groupName, membersToExclude)
				if err != nil {
					log.Printf("[ERROR]: could not exclude members from local group, reason: %v", err)
					return nil, fmt.Errorf("could not exclude members from local group, reason: %v", err)
				}
				log.Printf("[INFO]: members have been removed from local group %s", groupName)

				taskReport := openuem_nats.TaskReport{
					Name:    r.ID,
					StdOut:  stdout,
					StdErr:  stderr,
					Failed:  stderr != "",
					EndTime: time.Now().Local().Format(time.RFC3339Nano),
				}

				if stderr != "" {
					return &taskReport, nil
				}

				if stderr == "" {
					if err := dsc.SetTaskAsSuccessfull(r.ID, taskControlPath, t); err != nil {
						log.Printf("[INFO]: could not set task %s as successful in JSON control file", r.ID)
					}
				}

				return &taskReport, nil
			}

		} else {
			stdout, stderr, err := dsc.RemoveLocalGroup(groupName)
			if err != nil {
				log.Printf("[ERROR]: could not delete local group, reason: %v", err)
				return nil, fmt.Errorf("could not delete local group, reason: %v", err)
			}

			taskReport := openuem_nats.TaskReport{
				Name:    r.ID,
				StdOut:  stdout,
				StdErr:  stderr,
				Failed:  stderr != "",
				EndTime: time.Now().Local().Format(time.RFC3339Nano),
			}

			log.Printf("[INFO]: the local group %s has been deleted", groupName)

			if stderr == "" {
				if err := dsc.SetTaskAsSuccessfull(r.ID, taskControlPath, t); err != nil {
					log.Printf("[INFO]: could not set task %s as successful in JSON control file", r.ID)
				}
			}

			return &taskReport, nil
		}
	}

	return nil, nil
}

func (a *Agent) MSIPackageTask(r *wingetcfg.WinGetResource, taskControlPath string, t *dsc.TaskControl, force bool) (*openuem_nats.TaskReport, error) {

	ensure, err := getEnsureKey(r)
	if err != nil {
		return nil, err
	}

	path, err := getStringKey(r, "Path", -1, true)
	if err != nil {
		return nil, err
	}

	arguments, err := getStringKey(r, "Arguments", -1, false)
	if err != nil {
		return nil, err
	}

	logPath, err := getStringKey(r, "LogPath", -1, false)
	if err != nil {
		return nil, err
	}

	taskAlreadySuccessful := slices.Contains(t.Success, r.ID)

	if !taskAlreadySuccessful || force {
		if ensure == "Present" {
			stdout, stderr, err := dsc.InstallMSIPackage(path, arguments, logPath)
			if err != nil {
				log.Printf("[ERROR]: could not install MSI package reason: %v", err)
				return nil, fmt.Errorf("could not install MSI package reason: %v", err)
			}

			if stderr == "" {
				log.Printf("[INFO]: MSI package has been installed from %s", path)
			}

			taskReport := openuem_nats.TaskReport{
				Name:    r.ID,
				StdOut:  stdout,
				StdErr:  stderr,
				Failed:  stderr != "",
				EndTime: time.Now().Local().Format(time.RFC3339Nano),
			}

			if stderr == "" {
				if err := dsc.SetTaskAsSuccessfull(r.ID, taskControlPath, t); err != nil {
					log.Printf("[INFO]: could not set task %s as successful in JSON control file", r.ID)
				}
			}

			return &taskReport, nil

		} else {
			stdout, stderr, err := dsc.UninstallMSIPackage(path, arguments, logPath)
			if err != nil {
				log.Printf("[ERROR]: could not uninstall MSI package reason: %v", err)
				return nil, fmt.Errorf("could not uninstall MSI package reason: %v", err)
			}

			if stderr == "" {
				log.Printf("[INFO]: MSI package %s has been uninstalled", path)
			}

			taskReport := openuem_nats.TaskReport{
				Name:    r.ID,
				StdOut:  stdout,
				StdErr:  stderr,
				Failed:  stderr != "",
				EndTime: time.Now().Local().Format(time.RFC3339Nano),
			}

			if stderr == "" {
				if err := dsc.SetTaskAsSuccessfull(r.ID, taskControlPath, t); err != nil {
					log.Printf("[INFO]: could not set task %s as successful in JSON control file", r.ID)
				}
			}

			return &taskReport, nil
		}
	}

	return nil, nil

}

type PowerShellTask struct {
	ID        string
	Name      string
	Script    string
	RunConfig string
	Engine    string
}

func (a *Agent) PowershellTask(r *wingetcfg.WinGetResource, taskControlPath string, t *dsc.TaskControl, force bool) (*openuem_nats.TaskReport, error) {
	task := PowerShellTask{}

	script, ok := r.Settings["Script"]
	if ok {
		name, ok := r.Settings["Name"]
		if ok {
			id, ok := r.Settings["ID"]
			if ok {
				scriptRun, ok := r.Settings["ScriptRun"]
				task.ID = id.(string)
				task.Name = name.(string)
				task.Script = script.(string)

				if ok {
					task.RunConfig = scriptRun.(string)
				} else {
					task.RunConfig = "once"
				}

				if executable, ok := r.Settings["Executable"]; ok {
					task.Engine = executable.(string)
				}
			} else {
				log.Println("[ERROR]: could not find ID key in task's settings")
				return nil, errors.New("could not find ID key in task's settings")
			}
		} else {
			log.Println("[ERROR]: could not find Name key in task's settings")
			return nil, errors.New("could not find Name key in task's settings")
		}
	} else {
		log.Println("[ERROR]: could not find Script key in task's settings")
		return nil, errors.New("could not find script key in task's settings")
	}

	taskAlreadySuccessful := slices.Contains(t.Success, task.ID)
	if task.RunConfig == "once" {
		if !taskAlreadySuccessful || force {
			scriptsRun := strings.Split(a.Config.ScriptsRun, ",")
			if !slices.Contains(scriptsRun, task.ID) {
				stdout, stderr, err := a.ExecutePowerShellScript(task.Script, task.Engine)
				if err != nil {
					return nil, err
				}

				log.Printf("[INFO]: powershell script %s run successfully", task.Name)

				taskReport := openuem_nats.TaskReport{
					Name:    task.ID,
					StdOut:  stdout,
					StdErr:  stderr,
					Failed:  stderr != "",
					EndTime: time.Now().Local().Format(time.RFC3339Nano),
				}

				if stderr == "" {
					if err := dsc.SetTaskAsSuccessfull(r.ID, taskControlPath, t); err != nil {
						log.Printf("[INFO]: could not set task %s as successful in JSON control file", r.ID)
					}
				}

				return &taskReport, nil
			}
		}
	} else {
		stdout, stderr, err := a.ExecutePowerShellScript(task.Script, task.Engine)
		if err != nil {
			return nil, err
		}

		log.Printf("[INFO]: powershell script %s run successfully", task.ID)

		taskReport := openuem_nats.TaskReport{
			Name:    task.ID,
			StdOut:  stdout,
			StdErr:  stderr,
			Failed:  stderr != "",
			EndTime: time.Now().Local().Format(time.RFC3339Nano),
		}

		if stderr == "" {
			if err := dsc.SetTaskAsSuccessfull(r.ID, taskControlPath, t); err != nil {
				log.Printf("[INFO]: could not set task %s as successful in JSON control file", r.ID)
			}
		}

		return &taskReport, nil
	}

	return nil, nil
}

func getEnsureKey(r *wingetcfg.WinGetResource) (string, error) {
	value, ok := r.Settings["Ensure"].(string)
	if !ok {
		return "", errors.New("could not find the Ensure key")
	}
	if value != "Present" && value != "Absent" {
		return "", errors.New("unexpected Ensure key: " + value)
	}

	return value, nil
}

func getStringKey(r *wingetcfg.WinGetResource, key string, maxLength int, required bool) (string, error) {
	v, ok := r.Settings[key]
	if !ok {
		if required {
			return "", fmt.Errorf("%s is empty and is required", key)
		}
		return "", nil
	}

	value := v.(string)

	if maxLength > 0 && len(value) > maxLength {
		return "", fmt.Errorf("%s exceeds the %d character limit", key, maxLength)
	}

	return value, nil
}

func getBoolKey(r *wingetcfg.WinGetResource, key string, required bool) (bool, error) {
	v, ok := r.Settings[key]
	if !ok {
		if required {
			return false, fmt.Errorf("%s is empty and is required", key)
		}
		return false, nil
	}

	value := v.(bool)
	if !ok {
		return false, fmt.Errorf("could not find the %s key", key)
	}

	return value, nil
}

func getCommaSeparatedStringKey(r *wingetcfg.WinGetResource, key string, required bool) (string, error) {
	v, ok := r.Settings[key]
	if !ok {
		if required {
			return "", fmt.Errorf("%s is empty and is required", key)
		}
		return "", nil
	}

	values := strings.Split(v.(string), ";")

	csValues := []string{}
	for _, v := range values {
		csValues = append(csValues, fmt.Sprintf("'%s'", v))
	}

	return strings.Join(csValues, ", "), nil
}

func ReadDeploymentNotACK() ([]openuem_nats.DeployAction, error) {
	cwd, err := Getwd()
	if err != nil {
		return nil, err
	}

	filename := filepath.Join(cwd, "pending_acks.json")
	jsonFile, err := os.OpenFile(filename, os.O_RDWR|os.O_CREATE, 0644)
	if err != nil {
		return nil, err
	}
	defer jsonFile.Close()

	byteValue, err := io.ReadAll(jsonFile)
	if err != nil {
		return nil, err
	}

	jActions := JSONActions{}
	if len(byteValue) > 0 {
		err = json.Unmarshal(byteValue, &jActions)
		if err != nil {
			return nil, err
		}
		return jActions.Actions, nil
	}

	return []openuem_nats.DeployAction{}, nil
}

func SaveDeploymentsNotACK(actions []openuem_nats.DeployAction) error {
	cwd, err := Getwd()
	if err != nil {
		return err
	}

	filename := filepath.Join(cwd, "pending_acks.json")
	jsonFile, err := os.Create(filename)
	if err != nil {
		return err
	}
	defer jsonFile.Close()

	jActions := JSONActions{}
	jActions.Actions = actions

	byteValue, err := json.MarshalIndent(jActions, "", " ")
	if err != nil {
		return err
	}

	_, err = jsonFile.Write(byteValue)
	if err != nil {
		return err
	}

	return nil
}

func SaveDeploymentNotACK(action openuem_nats.DeployAction) error {
	var actions []openuem_nats.DeployAction
	cwd, err := Getwd()
	if err != nil {
		return err
	}

	filename := filepath.Join(cwd, "pending_acks.json")
	jsonFile, err := os.OpenFile(filename, os.O_RDWR|os.O_CREATE, 0644)
	if err != nil {
		return err
	}
	defer jsonFile.Close()

	byteValue, err := io.ReadAll(jsonFile)
	if err != nil {
		return err
	}

	jActions := JSONActions{}

	if len(byteValue) > 0 {
		err = json.Unmarshal(byteValue, &jActions)
		if err != nil {
			return err
		}
		actions = jActions.Actions
	}

	actions = append(actions, action)

	if err := SaveDeploymentsNotACK(actions); err != nil {
		return err
	}

	return nil
}

func (a *Agent) AgentRunTaskSubscribe() error {
	_, err := a.NATSConnection.QueueSubscribe("agent.windowstask."+a.Config.UUID, "openuem-agent-management", func(msg *nats.Msg) {
		var profileConfig openuem_nats.ProfileConfig

		// Unmarshal data
		profileReport := openuem_nats.ProfileReport{
			AgentID: a.Config.UUID,
		}

		if err := yaml.Unmarshal(msg.Data, &profileConfig); err != nil {
			log.Println("[ERROR]: could not unmarshall profile config")
			profileReport.Error = fmt.Sprintf("could not unmarshall profile config %v", err)

			response, err := yaml.Marshal(profileReport)
			if err != nil {
				log.Printf("[ERROR]: could not marshal response to agent.windowstask request, reason: %v", err)
				return
			}

			if err := msg.Respond(response); err != nil {
				log.Printf("[ERROR]: could not send response to agent.windowstask request, reason: %v", err)
				return
			}
			return
		}

		// Read task control file
		cwd, err := openuem_utils.GetWd()
		if err != nil {
			log.Printf("[ERROR]: could not get working directory, reason %v", err)
			return
		}
		taskControlPath := filepath.Join(cwd, "powershell", "tasks.json")
		taskControl, err := dsc.ReadTaskControlFile(taskControlPath)
		profileReport.ProfileID = profileConfig.ProfileID

		if err != nil {
			log.Printf("[ERROR]: tasks control file is not available, reason %v", err)
			return
		}

		cfg, err := yaml.Marshal(profileConfig.WinGetConfig)
		if err != nil {
			log.Printf("[ERROR]: could not marshal YAML file with Windows task configuration, reason: %v", err)

			response, err := json.Marshal(profileReport)
			if err != nil {
				log.Printf("[ERROR]: could not marshal response to agent.windowstask request, reason: %v", err)
				return
			}

			if err := msg.Respond(response); err != nil {
				log.Printf("[ERROR]: could not send response to agent.windowstask request, reason: %v", err)
				return
			}
			return
		}

		// All is fine, we can execute the task and we'll report later
		if err := msg.Respond(nil); err != nil {
			log.Printf("[ERROR]: could not send the response to agent.windowstask message")
		}

		tasks, err := a.ApplyConfiguration(profileConfig.ProfileID, cfg, profileConfig.Exclusions, profileConfig.Exclusions, taskControl, taskControlPath, true)
		if err != nil {
			log.Println("[ERROR]: could not apply YAML Windows task file")
			profileReport.Error = err.Error()

			// Report if application was successful or not
			if err := a.SendProfileReport(&profileReport); err != nil {
				log.Println("[ERROR]: could not report if profile was applied succesfully or no")
			}
			return
		}

		profileReport.Tasks = tasks
		profileReport.Success = true
		for _, t := range tasks {
			if t.Failed {
				profileReport.Success = false
			}
		}

		// Report as the task has finished
		if err := a.SendProfileReport(&profileReport); err != nil {
			log.Println("[ERROR]: could not report if profile was applied succesfully or no")
		}

	})

	if err != nil {
		return fmt.Errorf("[ERROR]: could not subscribe to agent windows task execution, reason: %v", err)
	}
	return nil
}

func (a *Agent) RunProfileSubscribe() error {
	_, err := a.NATSConnection.QueueSubscribe("agent.runprofile."+a.Config.UUID, "openuem-agent-management", func(msg *nats.Msg) {
		if err := msg.Respond(nil); err != nil {
			log.Printf("[ERROR]: could not respond to console request to run a profile, reason: %v", err)
		}

		msg, err := a.NATSConnection.Request("wingetcfg.profiles", msg.Data, 5*time.Minute)
		if err != nil {
			log.Printf("[ERROR]: could not send request to agent worker, reason: %v", err)
			if err := a.Config.SetRestartRequiredFlag(); err != nil {
				log.Printf("[ERROR]: could not set restart required flag, reason: %v\n", err)
			}
			return
		}

		a.ProcessProfileResponse(msg, true)
	})

	if err != nil {
		return fmt.Errorf("[ERROR]: could not subscribe to agent run profile subject, reason: %v", err)
	}
	return nil
}
