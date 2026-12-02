//go:build linux

package report

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/moby/sys/mountinfo"
	openuem_nats "github.com/open-uem/nats"
	"golang.org/x/sys/unix"
)

func (r *Report) getLogicalDisksInfo(debug bool) error {
	if debug {
		log.Println("[DEBUG]: logical disks info has been requested")
	}
	err := r.getLogicalDisksFromLinux(debug)
	if err != nil {
		log.Printf("[ERROR]: could not get logical disks information from mountinfo: %v", err)
		return err
	} else {
		log.Println("[INFO]: logical disks information has been retrieved from mountinfo")
	}
	return nil
}

func (r *Report) getLogicalDisksFromLinux(debug bool) error {

	// Filter out squashfs, tmpfs...
	filter := mountinfo.FSTypeFilter("ext4", "ext3", "ext2", "vfat", "btrfs", "xfs", "zfs")

	// Get Linux mount points
	mounts, err := mountinfo.GetMounts(filter)
	if err != nil {
		return err
	}

	for _, m := range mounts {
		var stat unix.Statfs_t
		if !strings.Contains(m.Mountpoint, "snap") {
			if debug {
				log.Println("[DEBUG]: logical disk info started for: ", m.Mountpoint)
			}
			if err := unix.Statfs(m.Mountpoint, &stat); err != nil {
				log.Printf("[ERROR]: could not get information for mountpoint %s, reason: %v", m.Mountpoint, err)
				continue
			}
			myDisk := openuem_nats.LogicalDisk{}
			myDisk.Label = m.Mountpoint
			myDisk.Filesystem = m.FSType

			totalSize := stat.Blocks * uint64(stat.Bsize)
			availableSize := stat.Bavail * uint64(stat.Bsize)
			myDisk.SizeInUnits = convertBytesToUnits(totalSize)
			myDisk.RemainingSpaceInUnits = convertBytesToUnits(availableSize)
			myDisk.Usage = int8(100 - (availableSize * 100 / totalSize))
			myDisk.BitLockerStatus = "Unsupported"
			myDisk.VolumeName = m.Source
			myDisk.IsRemovable = isRemovableDevice(m.Source)
			r.LogicalDisks = append(r.LogicalDisks, myDisk)
		}
	}

	return nil
}

func convertBytesToUnits(size uint64) string {
	units := fmt.Sprintf("%d MB", size/1_048_576)
	if size/1_048_576 >= 1000 {
		units = fmt.Sprintf("%d GB", size/1_073_741_824)
	}
	if size/1_073_741_824 >= 1000 {
		units = fmt.Sprintf("%d TB", size/1_099_511_628_000)
	}
	if size/1_099_511_628_000 >= 1000 {
		units = fmt.Sprintf("%d PB", size/1_099_511_628_000)
	}
	return units
}

// isRemovableDevice reports whether the block device backing a mount source
// is removable, according to the kernel sysfs interface. The source can be a
// partition (e.g. /dev/sda1, /dev/nvme0n1p1, /dev/mmcblk0p1) so we resolve the
// parent block device through /sys/class/block symlinks before reading the
// removable attribute. Unknown devices (device mapper, network mounts, ...)
// are reported as non-removable.
func isRemovableDevice(source string) bool {
	if !strings.HasPrefix(source, "/dev/") {
		return false
	}

	devName := strings.TrimPrefix(source, "/dev/")

	// Resolve the partition to its parent block device if possible
	sysfsPath := filepath.Join("/sys/class/block", devName)
	if resolved, err := filepath.EvalSymlinks(sysfsPath); err == nil {
		// A partition sysfs path contains the parent block device path
		// e.g. /sys/devices/.../block/sda/sda1 -> parent is sda
		parent := filepath.Dir(resolved)
		if _, err := os.Stat(filepath.Join(parent, "removable")); err == nil {
			sysfsPath = parent
		} else {
			sysfsPath = resolved
		}
	}

	data, err := os.ReadFile(filepath.Join(sysfsPath, "removable"))
	if err != nil {
		return false
	}

	return strings.TrimSpace(string(data)) == "1"
}
