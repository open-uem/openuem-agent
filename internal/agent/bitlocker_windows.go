//go:build windows

package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"unicode/utf16"

	"github.com/nats-io/nats.go"
	openuem_nats "github.com/open-uem/nats"
	"github.com/open-uem/openuem-agent/internal/commands/report"
)

var bitLockerDriveRegex = regexp.MustCompile(`^[A-Za-z]:$`)

func validBitLockerDrive(drive string) bool {
	return bitLockerDriveRegex.MatchString(drive)
}

func validBitLockerAction(action string) bool {
	switch action {
	case openuem_nats.BitLockerEncrypt,
		openuem_nats.BitLockerSuspend,
		openuem_nats.BitLockerResume,
		openuem_nats.BitLockerDecrypt,
		openuem_nats.BitLockerEnableAutoUnlock,
		openuem_nats.BitLockerDisableAutoUnlock,
		openuem_nats.BitLockerChangePassphrase:
		return true
	default:
		return false
	}
}

type bitLockerLogicalDisk struct {
	DriveType uint32
}

func isRemovableBitLockerDrive(drive string) (bool, error) {
	namespace := `root\cimv2`
	query := fmt.Sprintf("SELECT DriveType FROM Win32_LogicalDisk WHERE DeviceID = '%s'", drive)
	response := []bitLockerLogicalDisk{}

	if err := report.WMIQueryWithContext(context.Background(), query, &response, namespace); err != nil {
		return false, err
	}
	if len(response) != 1 {
		return false, fmt.Errorf("drive %s was not found", drive)
	}

	return response[0].DriveType == 2, nil
}

func bitLockerCommandScript(action openuem_nats.BitLockerAction) (string, error) {
	drive := strings.ToUpper(action.Drive)
	confirm := "-Confirm:$false -ErrorAction Stop"

	switch action.Action {
	case openuem_nats.BitLockerEncrypt:
		if action.Passphrase != "" {
			return fmt.Sprintf(`$pass = ConvertTo-SecureString -String $env:OPENUEM_BITLOCKER_PASSPHRASE -AsPlainText -Force
Enable-BitLocker -MountPoint '%s' -PasswordProtector -Password $pass -EncryptionMethod XtsAes256 %s | Out-Null
Write-Output 'BitLocker encryption has been started.'`, drive, confirm), nil
		}
		return fmt.Sprintf(`Enable-BitLocker -MountPoint '%s' -TpmProtector -EncryptionMethod XtsAes256 %s | Out-Null
Write-Output 'BitLocker encryption has been started.'`, drive, confirm), nil
	case openuem_nats.BitLockerSuspend:
		return fmt.Sprintf(`Suspend-BitLocker -MountPoint '%s' %s | Out-Null
Write-Output 'BitLocker protection has been suspended.'`, drive, confirm), nil
	case openuem_nats.BitLockerResume:
		return fmt.Sprintf(`Resume-BitLocker -MountPoint '%s' %s | Out-Null
Write-Output 'BitLocker protection has been resumed.'`, drive, confirm), nil
	case openuem_nats.BitLockerDecrypt:
		return fmt.Sprintf(`Disable-BitLocker -MountPoint '%s' %s | Out-Null
Write-Output 'BitLocker decryption has been started.'`, drive, confirm), nil
	case openuem_nats.BitLockerEnableAutoUnlock:
		return fmt.Sprintf(`Enable-BitLockerAutoUnlock -MountPoint '%s' %s | Out-Null
Write-Output 'BitLocker auto-unlock has been enabled.'`, drive, confirm), nil
	case openuem_nats.BitLockerDisableAutoUnlock:
		return fmt.Sprintf(`Disable-BitLockerAutoUnlock -MountPoint '%s' %s | Out-Null
Write-Output 'BitLocker auto-unlock has been disabled.'`, drive, confirm), nil
	case openuem_nats.BitLockerChangePassphrase:
		return fmt.Sprintf(`$volumeCim = Get-CimInstance -Namespace root/CIMV2/Security/MicrosoftVolumeEncryption -ClassName Win32_EncryptableVolume -Filter "DriveLetter='%s'" -ErrorAction Stop
$protectors = Invoke-CimMethod -InputObject $volumeCim -MethodName GetKeyProtectors -Arguments @{ KeyProtectorType = 8 } -ErrorAction Stop
$protectorId = @($protectors.VolumeKeyProtectorID)[0]
if (-not $protectorId) {
	throw "No password protector was found on drive %s."
}
$bitLockerVolume = Get-BitLockerVolume -MountPoint '%s' -ErrorAction Stop
$recoveryProtectorIds = @($bitLockerVolume.KeyProtector | Where-Object { $_.KeyProtectorType -eq 'RecoveryPassword' } | Select-Object -ExpandProperty KeyProtectorId)
$addedRecoveryProtectorId = $null
if ($recoveryProtectorIds.Count -eq 0) {
	$groups = 1..8 | ForEach-Object { '{0:d6}' -f (Get-Random -Maximum 1000000) }
	$recoveryPassword = $groups -join '-'
	$beforeRecoveryProtectorIds = @($recoveryProtectorIds)
	Add-BitLockerKeyProtector -MountPoint '%s' -RecoveryPasswordProtector -RecoveryPassword $recoveryPassword -Confirm:$false -ErrorAction Stop | Out-Null
	$afterRecoveryProtectorIds = @((Get-BitLockerVolume -MountPoint '%s' -ErrorAction Stop).KeyProtector | Where-Object { $_.KeyProtectorType -eq 'RecoveryPassword' } | Select-Object -ExpandProperty KeyProtectorId)
	$addedRecoveryProtectorId = @($afterRecoveryProtectorIds | Where-Object { $beforeRecoveryProtectorIds -notcontains $_ })[0]
}
$rotationError = $null
try {
	$result = Invoke-CimMethod -InputObject $volumeCim -MethodName ChangePassphrase -Arguments @{ VolumeKeyProtectorID = $protectorId; NewPassphrase = $env:OPENUEM_BITLOCKER_NEWPASSPHRASE } -ErrorAction Stop
	if ($result.ReturnValue -ne 0) {
		throw "ChangePassphrase failed with return code $($result.ReturnValue)."
	}
} catch {
	$rotationError = $_
}
$cleanupError = $null
if ($addedRecoveryProtectorId) {
	try {
		Remove-BitLockerKeyProtector -MountPoint '%s' -KeyProtectorId $addedRecoveryProtectorId -Confirm:$false -ErrorAction Stop | Out-Null
	} catch {
		$cleanupError = $_
	}
}
if ($rotationError) {
	throw $rotationError.Exception.Message
}
if ($cleanupError) {
	Write-Output 'BitLocker passphrase has been changed, but the temporary recovery protector could not be removed.'
} else {
	Write-Output 'BitLocker passphrase has been changed.'
}`, drive, drive, drive, drive, drive, drive), nil
	default:
		return "", fmt.Errorf("unsupported BitLocker action")
	}
}

func bitLockerScript(action openuem_nats.BitLockerAction) (string, error) {
	commandScript, err := bitLockerCommandScript(action)
	if err != nil {
		return "", err
	}

	drive := strings.ToUpper(action.Drive)
	return fmt.Sprintf(`try {
	$volume = Get-BitLockerVolume -MountPoint '%s' -ErrorAction Stop
	if ($null -eq $volume) {
		throw "Drive %s was not found or is not supported by BitLocker."
	}
%s
} catch {
	[Console]::Error.WriteLine($_.Exception.Message)
	exit 1
}`, drive, drive, commandScript), nil
}

func encodePowerShellScript(script string) string {
	utf16Script := utf16.Encode([]rune(script))
	encodedBytes := make([]byte, len(utf16Script)*2)
	for i, c := range utf16Script {
		binary.LittleEndian.PutUint16(encodedBytes[i*2:], c)
	}
	return base64.StdEncoding.EncodeToString(encodedBytes)
}

func executeBitLockerPowerShell(script string, env map[string]string) (string, string, error) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-EncodedCommand", encodePowerShellScript(script))
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Env = os.Environ()
	for key, value := range env {
		cmd.Env = append(cmd.Env, key+"="+value)
	}

	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func bitLockerErrorMessage(err error, stderr string) string {
	if strings.TrimSpace(stderr) != "" {
		return strings.TrimSpace(stderr)
	}
	if err != nil {
		return err.Error()
	}
	return "unknown BitLocker error"
}

func (a *Agent) BitLockerSubscribe() error {
	_, err := a.NATSConnection.QueueSubscribe("agent.bitlocker."+a.Config.UUID, "openuem-agent-management", func(msg *nats.Msg) {
		log.Println("[INFO]: BitLocker action request received")

		action := openuem_nats.BitLockerAction{}
		result := openuem_nats.BitLockerResult{}

		if err := json.Unmarshal(msg.Data, &action); err != nil {
			result.Success = false
			result.Message = fmt.Sprintf("could not unmarshal BitLocker action: %v", err)
			respondToBitLockerRequest(msg, result)
			return
		}

		action.Drive = strings.ToUpper(strings.TrimSpace(action.Drive))
		result.Action = action.Action
		result.Drive = action.Drive

		if !validBitLockerAction(action.Action) {
			result.Success = false
			result.Message = "unsupported BitLocker action"
			respondToBitLockerRequest(msg, result)
			return
		}

		if !validBitLockerDrive(action.Drive) {
			result.Success = false
			result.Message = "invalid drive letter"
			respondToBitLockerRequest(msg, result)
			return
		}

		needsPassphrase := action.Action == openuem_nats.BitLockerEncrypt && action.Passphrase != ""
		if action.Action == openuem_nats.BitLockerChangePassphrase && action.NewPassphrase == "" {
			result.Success = false
			result.Message = "new passphrase is required"
			respondToBitLockerRequest(msg, result)
			return
		}
		if needsPassphrase && len(action.Passphrase) < 8 {
			result.Success = false
			result.Message = "passphrase must contain at least 8 characters"
			respondToBitLockerRequest(msg, result)
			return
		}
		if action.Action == openuem_nats.BitLockerChangePassphrase && len(action.NewPassphrase) < 8 {
			result.Success = false
			result.Message = "new passphrase must contain at least 8 characters"
			respondToBitLockerRequest(msg, result)
			return
		}

		if action.Action == openuem_nats.BitLockerEncrypt && action.Passphrase == "" {
			isRemovable, err := isRemovableBitLockerDrive(action.Drive)
			if err != nil {
				result.Success = false
				result.Message = fmt.Sprintf("could not inspect drive type: %v", err)
				respondToBitLockerRequest(msg, result)
				return
			}
			if isRemovable {
				result.Success = false
				result.Message = "passphrase is required for removable drives"
				respondToBitLockerRequest(msg, result)
				return
			}
		}

		script, err := bitLockerScript(action)
		if err != nil {
			result.Success = false
			result.Message = err.Error()
			respondToBitLockerRequest(msg, result)
			return
		}

		env := map[string]string{}
		if action.Passphrase != "" {
			env["OPENUEM_BITLOCKER_PASSPHRASE"] = action.Passphrase
		}
		if action.NewPassphrase != "" {
			env["OPENUEM_BITLOCKER_NEWPASSPHRASE"] = action.NewPassphrase
		}

		stdout, stderr, err := executeBitLockerPowerShell("$ErrorActionPreference = 'Stop'\n$ProgressPreference = 'SilentlyContinue'\n"+script, env)
		if err != nil || strings.TrimSpace(stderr) != "" {
			result.Success = false
			result.Message = bitLockerErrorMessage(err, stderr)
		} else {
			result.Success = true
			result.Message = strings.TrimSpace(stdout)
			if result.Message == "" {
				result.Message = "BitLocker action completed."
			}
		}

		respondToBitLockerRequest(msg, result)
	})

	if err != nil {
		return fmt.Errorf("[ERROR]: could not subscribe to agent BitLocker action, reason: %v", err)
	}
	return nil
}

func respondToBitLockerRequest(msg *nats.Msg, result openuem_nats.BitLockerResult) {
	data, err := json.Marshal(result)
	if err != nil {
		log.Printf("[ERROR]: could not marshal BitLocker result, reason: %v", err)
		return
	}
	if err := msg.Respond(data); err != nil {
		log.Printf("[ERROR]: could not respond to BitLocker action message, reason: %v", err)
	}
}
