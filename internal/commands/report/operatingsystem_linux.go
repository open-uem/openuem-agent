//go:build linux

package report

import (
	"log"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/zcalusic/sysinfo"
)

func (r *Report) getOperatingSystemInfo(debug bool) error {
	var si sysinfo.SysInfo

	si.GetSysInfo()

	if debug {
		log.Println("[DEBUG]: operating system info has been requested")
	}

	// #206: prefer the distribution's own NAME (e.g. Kubuntu, Xubuntu) over the
	// vendor, which resolves to the base distribution (Ubuntu) for derivates.
	distro := osReleaseValue("NAME")

	// Ubuntu flavors (Xubuntu, Lubuntu, ...) keep NAME="Ubuntu" in os-release,
	// so the flavor can only be told apart by its installed desktop meta-package.
	if distro == "Ubuntu" || distro == "" {
		if flavor := ubuntuFlavor(); flavor != "" {
			distro = flavor
		}
	}

	if distro == "" {
		distro = si.OS.Vendor
	}

	if si.OS.Release == "" {
		r.OperatingSystem.Version = distro + " " + si.OS.Version
	} else {
		r.OperatingSystem.Version = distro + " " + si.OS.Release
	}

	if r.OperatingSystem.Version == "" {
		r.OperatingSystem.Version = "Undetected"
	}

	r.OperatingSystem.Description = si.OS.Name

	r.OperatingSystem.Edition = si.OS.Release
	if r.OperatingSystem.Edition == "" {
		r.OperatingSystem.Edition = "Undetected"
	}

	r.OperatingSystem.Arch = si.OS.Architecture
	if r.OperatingSystem.Arch == "" {
		r.OperatingSystem.Arch = "Undetected"
	}

	if err := r.getOSInstallationDate(); err != nil {
		log.Printf("[ERROR]: could not get OS installation date: %v", err)
		return err
	} else {
		log.Printf("[INFO]: OS installation date has been retrieved from Linux")
	}

	if err := r.getSysBootupTime(); err != nil {
		log.Printf("[ERROR]: could not get system boot up time: %v", err)
		return err
	} else {
		log.Printf("[INFO]: system boot up time has been retrieved from Linux")
	}

	if debug {
		log.Println("[DEBUG]: username info has been requested")
	}
	if err := r.getUsername(); err != nil {
		log.Printf("[ERROR]: could not get current username from Linux: %v", err)
		return err
	} else {
		log.Printf("[INFO]: linux username has been retrieved from Linux")
	}
	return nil
}


// osReleaseValue returns a value from /etc/os-release (or /usr/lib/os-release),
// unquoting it if needed.
func osReleaseValue(key string) string {
	for _, path := range []string{"/etc/os-release", "/usr/lib/os-release"} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			k, v, ok := strings.Cut(line, "=")
			if !ok || k != key {
				continue
			}
			return strings.Trim(v, `"`)
		}
	}
	return ""
}

// ubuntuFlavors maps the desktop meta-package of each Ubuntu flavor to the
// name it should report.
var ubuntuFlavors = []struct {
	pkg  string
	name string
}{
	{"xubuntu-desktop", "Xubuntu"},
	{"kubuntu-desktop", "Kubuntu"},
	{"lubuntu-desktop", "Lubuntu"},
	{"ubuntu-mate-desktop", "Ubuntu MATE"},
	{"ubuntubudgie-desktop", "Ubuntu Budgie"},
	{"ubuntustudio-desktop", "Ubuntu Studio"},
	{"ubuntukylin-desktop", "Ubuntu Kylin"},
	{"ubuntu-unity-desktop", "Ubuntu Unity"},
	{"ubuntucinnamon-desktop", "Ubuntu Cinnamon"},
	{"edubuntu-desktop", "Edubuntu"},
}

// ubuntuFlavor returns the Ubuntu flavor name (e.g. Xubuntu) when exactly one
// flavor desktop meta-package is installed according to the dpkg status file.
// Returns "" for plain Ubuntu, non-dpkg systems, or ambiguous setups where
// several flavor meta-packages coexist.
func ubuntuFlavor() string {
	data, err := os.ReadFile("/var/lib/dpkg/status")
	if err != nil {
		return ""
	}

	installed := map[string]bool{}
	pkg := ""
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "Package: ") {
			pkg = strings.TrimPrefix(line, "Package: ")
		} else if strings.HasPrefix(line, "Status: ") {
			installed[pkg] = line == "Status: install ok installed"
		}
	}

	flavor := ""
	for _, f := range ubuntuFlavors {
		if installed[f.pkg] {
			if flavor != "" {
				return ""
			}
			flavor = f.name
		}
	}
	return flavor
}

func (r *Report) getUsername() error {
	username := ""
	cmd := "who | grep -m1 seat0 | awk '{print $1}'"
	out, err := exec.Command("bash", "-c", cmd).Output()
	if err != nil {
		return err
	}
	username = strings.TrimSpace(string(out))

	// Exception for KDE neon
	if username == "" {
		cmd := "who | grep -m1 ':0' | awk '{print $1}'"
		out, err = exec.Command("bash", "-c", cmd).Output()
		if err != nil {
			return err
		}
		username = strings.TrimSpace(string(out))
	} else {
		if username == "gdm" || username == "sddm" {
			username = ""
		}
	}

	r.OperatingSystem.Username = username

	return nil
}

func (r *Report) getOSInstallationDate() error {
	// Ref: https://unix.stackexchange.com/questions/9971/how-do-i-find-how-long-ago-a-linux-system-was-installed
	cmd := "ls -alct --full-time /|tail -1|awk '{print $6}'"
	out, err := exec.Command("bash", "-c", cmd).Output()
	if err != nil {
		return err
	}

	installationDate := strings.TrimSpace(string(out))

	// try to get /etc/machine-id date
	if installationDate == "1970-01-01" {
		cmd := "ls -alct --full-time /etc/machine-id |tail -1|awk '{print $6}'"
		out, err = exec.Command("bash", "-c", cmd).Output()
		if err != nil {
			return err
		}
		installationDate = strings.TrimSpace(string(out))
	}

	t, err := time.Parse("2006-01-02", installationDate)
	if err != nil {
		return err
	}

	r.OperatingSystem.InstallDate = t
	return nil
}

func (r *Report) getSysBootupTime() error {
	in := &syscall.Sysinfo_t{}
	err := syscall.Sysinfo(in)
	if err != nil {
		return err
	}

	now := time.Now()
	r.OperatingSystem.LastBootUpTime = now.Add(time.Duration(-1*in.Uptime) * time.Second)

	return nil
}
