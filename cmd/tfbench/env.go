package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// collectEnvironment builds the run fingerprint without recording any
// hostname, IP address, username or filesystem path.
func collectEnvironment(ctx context.Context, repoRoot, ffmpeg, ffprobe, tempDir string) Environment {
	commit, _ := gitOutput(ctx, repoRoot, "rev-parse", "HEAD")
	version, _ := gitOutput(ctx, repoRoot, "describe", "--tags", "--always", "--dirty")

	env := Environment{
		Commit:         fallbackString(commit, "unknown"),
		Version:        fallbackString(version, "unknown"),
		ServerVersion:  "unknown",
		GoVersion:      runtime.Version(),
		FFmpegVersion:  ffmpegVersionLine(ctx, ffmpeg),
		FFprobeVersion: ffmpegVersionLine(ctx, ffprobe),
		OS:             runtime.GOOS,
		OSRelease:      readOSRelease(),
		Kernel:         readKernelRelease(),
		Arch:           runtime.GOARCH,
		CPUModel:       readCPUModel(),
		CPUCount:       runtime.NumCPU(),
		RAMBytes:       readTotalRAM(),
		GPU:            detectGPU("/sys/class/drm", "/dev"),
		DiskClass:      diskClassForPath(tempDir),
	}
	if env.CPUModel == "" {
		env.CPUModel = "unknown"
	}
	if env.Kernel == "" {
		env.Kernel = "unknown"
	}
	if env.DiskClass == "" {
		env.DiskClass = "unknown"
	}
	return env
}

func fallbackString(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return strings.TrimSpace(v)
}

func gitOutput(ctx context.Context, repoRoot string, args ...string) (string, error) {
	cmdArgs := append([]string{"-C", repoRoot}, args...)
	out, err := exec.CommandContext(ctx, "git", cmdArgs...).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func readKernelRelease() string {
	data, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// readOSRelease returns PRETTY_NAME from /etc/os-release when present, else
// an empty string.
func readOSRelease() string {
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return ""
	}
	return parseOSRelease(string(data))
}

func parseOSRelease(text string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "PRETTY_NAME=") {
			continue
		}
		v := strings.TrimPrefix(line, "PRETTY_NAME=")
		v = strings.Trim(v, "\"'")
		return strings.TrimSpace(v)
	}
	return ""
}

// parseCPUModel extracts the model name (x86) or Hardware line (some ARM
// kernels) from /proc/cpuinfo.
func parseCPUModel(text string) string {
	for _, line := range strings.Split(text, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "model name", "hardware":
			if v := strings.TrimSpace(val); v != "" {
				return v
			}
		}
	}
	return ""
}

func readCPUModel() string {
	data, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return ""
	}
	return parseCPUModel(string(data))
}

// parseMemTotalBytes extracts MemTotal from /proc/meminfo and converts its
// kB value to bytes.
func parseMemTotalBytes(text string) uint64 {
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "MemTotal:" {
			kb, err := strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				return 0
			}
			return kb * 1024
		}
	}
	return 0
}

func readTotalRAM() uint64 {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	return parseMemTotalBytes(string(data))
}

// detectGPU inspects DRM card vendor identifiers and NVIDIA device nodes. It
// records vendor classes only, never a serial or device path.
func detectGPU(drmDir, devDir string) GPUInfo {
	info := GPUInfo{Vendors: []string{}}
	seen := map[string]bool{}
	add := func(v string) {
		if v != "" && !seen[v] {
			seen[v] = true
			info.Vendors = append(info.Vendors, v)
		}
	}
	cards, _ := filepath.Glob(filepath.Join(drmDir, "card*"))
	for _, card := range cards {
		if strings.Contains(filepath.Base(card), "-") {
			// card0-HDMI-A-1 connector entries are not cards
			continue
		}
		data, err := os.ReadFile(filepath.Join(card, "device", "vendor"))
		if err != nil {
			continue
		}
		add(gpuVendorName(strings.TrimSpace(string(data))))
	}
	if matches, _ := filepath.Glob(filepath.Join(devDir, "nvidia[0-9]*")); len(matches) > 0 {
		add("nvidia")
	}
	if matches, _ := filepath.Glob(filepath.Join(devDir, "dri", "renderD*")); len(matches) > 0 && len(info.Vendors) == 0 {
		add("drm")
	}
	info.Present = len(info.Vendors) > 0
	return info
}

func gpuVendorName(vendorID string) string {
	switch strings.ToLower(strings.TrimSpace(vendorID)) {
	case "0x10de":
		return "nvidia"
	case "0x1002", "0x1022":
		return "amd"
	case "0x8086":
		return "intel"
	case "0x5143":
		return "qualcomm"
	case "0x13b5":
		return "arm"
	case "":
		return ""
	default:
		return "other"
	}
}

// classifyDiskDevice maps a block device name and its rotational flag to a
// generic disk class.
func classifyDiskDevice(name, rotational string) string {
	lname := strings.ToLower(name)
	switch {
	case strings.Contains(lname, "nvme"):
		return "nvme"
	case strings.HasPrefix(lname, "mmc"):
		return "mmc"
	case strings.HasPrefix(lname, "loop") || strings.HasPrefix(lname, "ram") || strings.HasPrefix(lname, "zram"):
		return "memory"
	}
	switch strings.TrimSpace(rotational) {
	case "0":
		return "ssd"
	case "1":
		return "hdd"
	default:
		return "unknown"
	}
}
