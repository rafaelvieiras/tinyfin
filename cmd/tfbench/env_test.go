package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseCPUModel(t *testing.T) {
	x86 := "processor\t: 0\nvendor_id\t: GenuineIntel\nmodel name\t: Synthetic CPU 9000\nflags\t: fpu\n"
	if got := parseCPUModel(x86); got != "Synthetic CPU 9000" {
		t.Errorf("x86 model = %q", got)
	}
	arm := "processor\t: 0\nHardware\t: Synthetic ARM Board\n"
	if got := parseCPUModel(arm); got != "Synthetic ARM Board" {
		t.Errorf("arm model = %q", got)
	}
	if got := parseCPUModel(""); got != "" {
		t.Errorf("empty model = %q", got)
	}
}

func TestParseMemTotalBytes(t *testing.T) {
	text := "MemTotal:       16384000 kB\nMemFree:          100 kB\n"
	if got := parseMemTotalBytes(text); got != 16384000*1024 {
		t.Errorf("MemTotal = %d", got)
	}
	if got := parseMemTotalBytes("MemTotal: garbage kB\n"); got != 0 {
		t.Errorf("bad MemTotal = %d, want 0", got)
	}
}

func TestParseOSRelease(t *testing.T) {
	text := "NAME=\"Example Linux\"\nPRETTY_NAME=\"Example Linux 1.0\"\nID=example\n"
	if got := parseOSRelease(text); got != "Example Linux 1.0" {
		t.Errorf("PRETTY_NAME = %q", got)
	}
	if got := parseOSRelease("NAME=NoPretty\n"); got != "" {
		t.Errorf("missing PRETTY_NAME = %q", got)
	}
}

func TestDetectGPU(t *testing.T) {
	root := t.TempDir()
	drm := filepath.Join(root, "drm")
	dev := filepath.Join(root, "dev")
	if err := os.MkdirAll(filepath.Join(drm, "card0", "device"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(drm, "card0-HDMI-A-1", "device"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(drm, "card0", "device", "vendor"), []byte("0x10de\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(drm, "card1", "device"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(drm, "card1", "device", "vendor"), []byte("0x8086\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := detectGPU(drm, dev)
	if !got.Present || len(got.Vendors) != 2 || got.Vendors[0] != "nvidia" || got.Vendors[1] != "intel" {
		t.Fatalf("gpu = %+v", got)
	}
	empty := detectGPU(filepath.Join(root, "missing"), filepath.Join(root, "missing-dev"))
	if empty.Present || len(empty.Vendors) != 0 {
		t.Fatalf("empty gpu = %+v", empty)
	}
}

func TestClassifyDiskDevice(t *testing.T) {
	for _, c := range []struct{ name, rot, want string }{
		{"nvme0n1", "0", "nvme"},
		{"sda", "0", "ssd"},
		{"sda", "1", "hdd"},
		{"mmcblk0", "1", "mmc"},
		{"loop0", "0", "memory"},
		{"weird", "", "unknown"},
	} {
		if got := classifyDiskDevice(c.name, c.rot); got != c.want {
			t.Errorf("%s/%s = %q, want %q", c.name, c.rot, got, c.want)
		}
	}
}

func TestCollectEnvironmentHasNoPrivateData(t *testing.T) {
	temp := t.TempDir()
	env := collectEnvironment(context.Background(), findRepoRootForTest(t), "tfbench-no-such-ffmpeg", "tfbench-no-such-ffprobe", temp)
	if env.OS == "" || env.Arch == "" || env.CPUCount <= 0 || env.GoVersion == "" {
		t.Fatalf("environment incomplete: %+v", env)
	}
	if env.FFmpegVersion != "unknown" || env.FFprobeVersion != "unknown" {
		t.Errorf("missing tools should report unknown, got %q / %q", env.FFmpegVersion, env.FFprobeVersion)
	}
	if env.DiskClass == "" {
		t.Error("disk class empty")
	}
	data, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if strings.Contains(text, temp) {
		t.Errorf("environment leaked temp path: %s", text)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.Contains(text, home) {
		t.Errorf("environment leaked home directory: %s", text)
	}
}

func findRepoRootForTest(t *testing.T) string {
	t.Helper()
	root, err := findRepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	return root
}
