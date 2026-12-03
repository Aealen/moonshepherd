//go:build linux

package agentd

import (
	"testing"
)

func TestParseMountInfoFiltersPseudoAndUnescapes(t *testing.T) {
	input := "36 25 8:1 / / rw,relatime - ext4 /dev/sda1 rw\n" +
		"37 25 0:44 / /proc rw,nosuid - proc proc rw\n" +
		"38 25 8:2 / /data\\040disk rw,relatime - xfs /dev/sda2 rw\n" +
		"39 25 0:50 / /sys rw,nosuid - sysfs sysfs rw\n" +
		"bad line\n"
	got := parseMountInfo(input)
	if len(got) != 2 || got[0].mountPoint != "/" || got[1].mountPoint != "/data disk" {
		t.Fatalf("unexpected mounts: %+v", got)
	}
}

func TestDiskSnapshotsContainRootAndByteCapacity(t *testing.T) {
	disks := diskSnapshots()
	if len(disks) == 0 {
		t.Fatal("expected at least the root filesystem")
	}
	foundRoot := false
	for _, d := range disks {
		if d.Path == "/" {
			foundRoot = true
			if d.TotalBytes == 0 || d.UsedBytes > d.TotalBytes {
				t.Fatalf("invalid root capacity: %+v", d)
			}
		}
	}
	if !foundRoot {
		t.Fatalf("root mount missing: %+v", disks)
	}
}

func TestCollectHeartbeatKeepsLegacyRootDisk(t *testing.T) {
	p := collectHeartbeat()
	if p.Disk == nil || p.Disk.Path != "/" {
		t.Fatalf("legacy root disk missing: %+v", p.Disk)
	}
	if len(p.Disks) == 0 {
		t.Fatal("new disk snapshots should be populated")
	}
	if p.Disks[0].Path == "" {
		t.Fatal("mount path must be present")
	}
}
