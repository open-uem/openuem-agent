//go:build windows

package agent

import (
	"strings"
	"testing"

	openuem_nats "github.com/open-uem/nats"
)

func TestBitLockerDriveValidation(t *testing.T) {
	valid := []string{"C:", "d:", "Z:"}
	for _, drive := range valid {
		if !validBitLockerDrive(drive) {
			t.Fatalf("expected %s to be valid", drive)
		}
	}

	invalid := []string{"", "C", "C:\\", "C:/", "1:", "CC:", "C:'", "../C:"}
	for _, drive := range invalid {
		if validBitLockerDrive(drive) {
			t.Fatalf("expected %s to be invalid", drive)
		}
	}
}

func TestBitLockerScriptDoesNotEmbedPassphrase(t *testing.T) {
	secret := "super-secret-passphrase"
	script, err := bitLockerScript(openuem_nats.BitLockerAction{
		Action:     openuem_nats.BitLockerEncrypt,
		Drive:      "D:",
		Passphrase: secret,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(script, secret) {
		t.Fatal("passphrase was embedded in PowerShell script")
	}
	if !strings.Contains(script, "OPENUEM_BITLOCKER_PASSPHRASE") {
		t.Fatal("passphrase was not read from child process environment")
	}
}

func TestBitLockerChangePassphraseUsesWMIAndTemporaryRecoveryProtector(t *testing.T) {
	script, err := bitLockerScript(openuem_nats.BitLockerAction{
		Action:        openuem_nats.BitLockerChangePassphrase,
		Drive:         "D:",
		NewPassphrase: "new-secret-passphrase",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(script, "ChangePassphrase") {
		t.Fatal("passphrase rotation must use the WMI ChangePassphrase method")
	}
	if !strings.Contains(script, "-RecoveryPasswordProtector") || !strings.Contains(script, "Remove-BitLockerKeyProtector") {
		t.Fatal("passphrase rotation does not manage the temporary recovery protector required by BitLocker")
	}
	if strings.Contains(script, "new-secret-passphrase") {
		t.Fatal("new passphrase was embedded in PowerShell script")
	}
}
func TestBitLockerScriptChecksVolumeExists(t *testing.T) {
	script, err := bitLockerScript(openuem_nats.BitLockerAction{
		Action: openuem_nats.BitLockerSuspend,
		Drive:  "Z:",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(script, "Get-BitLockerVolume -MountPoint 'Z:' -ErrorAction Stop") {
		t.Fatal("script does not validate that the volume exists")
	}
}
func TestBitLockerScriptStopsOnCmdletErrors(t *testing.T) {
	script, err := bitLockerScript(openuem_nats.BitLockerAction{
		Action: openuem_nats.BitLockerDecrypt,
		Drive:  "Z:",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(script, "try {") || !strings.Contains(script, "exit 1") {
		t.Fatal("script does not stop execution on cmdlet errors")
	}
	if !strings.Contains(script, "-ErrorAction Stop") {
		t.Fatal("cmdlets do not use terminating errors")
	}
}
func TestEncodePowerShellScript(t *testing.T) {
	encoded := encodePowerShellScript("Write-Output 'hello'")
	if encoded == "" || strings.Contains(encoded, "hello") {
		t.Fatal("script was not encoded correctly")
	}
}
