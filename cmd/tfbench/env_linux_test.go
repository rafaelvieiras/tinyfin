//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinuxDevMajorMinor(t *testing.T) {
	major, minor := linuxDevMajorMinor(0x1f)
	if major != 0 || minor != 31 {
		t.Errorf("0x1f -> %d:%d, want 0:31", major, minor)
	}
	// 259:2 is a common nvme partition encoding: major low bits and high bits.
	dev := (uint64(259) << 8) | 2
	m, n := linuxDevMajorMinor(dev)
	if m != 259 || n != 2 {
		t.Errorf("259:2 -> %d:%d", m, n)
	}
}

func TestParseMountInfoAndLongestMount(t *testing.T) {
	text := "35 2 0:30 / / rw,relatime shared:1 - btrfs /dev/nvme0n1p2 rw,ssd\n" +
		"36 35 0:31 / /tmp rw,nosuid - tmpfs tmpfs rw\n" +
		"37 35 8:1 / /data\\040space rw - ext4 /dev/sda1 rw\n"
	entries := parseMountInfo(text)
	if len(entries) != 3 {
		t.Fatalf("entries = %d", len(entries))
	}
	if entries[1].mountPoint != "/tmp" || entries[1].fsType != "tmpfs" || entries[1].source != "tmpfs" {
		t.Errorf("entry 1 = %+v", entries[1])
	}
	if entries[2].mountPoint != "/data space" || entries[2].source != "/dev/sda1" {
		t.Errorf("entry 2 = %+v", entries[2])
	}
	m, ok := longestMountForPath(entries, "/tmp/bench/file")
	if !ok || m.mountPoint != "/tmp" {
		t.Errorf("longest for /tmp = %+v, %v", m, ok)
	}
	if m, _ := longestMountForPath(entries, "/data space/x"); m.mountPoint != "/data space" {
		t.Errorf("longest for escaped mount = %+v", m)
	}
	if got := diskClassFromMount(mountEntry{fsType: "tmpfs"}); got != "memory" {
		t.Errorf("tmpfs class = %q", got)
	}
}

func TestDiskClassFromSysfs(t *testing.T) {
	root := t.TempDir()
	devDir := filepath.Join(root, "devices", "block", "sda")
	if err := os.MkdirAll(filepath.Join(devDir, "queue"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(devDir, "queue", "rotational"), []byte("0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "dev", "block"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "dev", "block", "8:0")
	if err := os.Symlink(devDir, link); err != nil {
		t.Fatal(err)
	}
	if got := diskClassFromSysfs(root, 8, 0); got != "ssd" {
		t.Errorf("disk class = %q, want ssd", got)
	}
	if got := diskClassFromSysfs(root, 99, 99); got != "unknown" {
		t.Errorf("missing device class = %q, want unknown", got)
	}
}
