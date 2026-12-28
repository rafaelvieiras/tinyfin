//go:build linux

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// linuxDevMajorMinor decodes a Linux dev_t with the glibc encoding used by
// the kernel's stat(2) ABI.
func linuxDevMajorMinor(dev uint64) (major, minor uint64) {
	major = ((dev >> 8) & 0xfff) | ((dev >> 32) & 0xfffff000)
	minor = (dev & 0xff) | ((dev >> 12) & 0xffffff00)
	return major, minor
}

type mountEntry struct {
	mountPoint string
	fsType     string
	source     string
}

// parseMountInfo extracts mountPoint, filesystem type and source device from
// /proc/self/mountinfo lines.
func parseMountInfo(text string) []mountEntry {
	var out []mountEntry
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		left, right, ok := strings.Cut(line, " - ")
		if !ok {
			continue
		}
		lf := strings.Fields(left)
		rf := strings.Fields(right)
		if len(lf) < 5 || len(rf) < 2 {
			continue
		}
		out = append(out, mountEntry{
			mountPoint: unescapeMountPath(lf[4]),
			fsType:     rf[0],
			source:     unescapeMountPath(rf[1]),
		})
	}
	return out
}

// unescapeMountPath decodes the octal escapes the kernel writes for spaces,
// tabs, newlines and backslashes in mountinfo paths.
func unescapeMountPath(s string) string {
	repl := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	return repl.Replace(s)
}

func longestMountForPath(entries []mountEntry, path string) (mountEntry, bool) {
	clean := filepath.Clean(path)
	var best mountEntry
	found := false
	for _, e := range entries {
		mp := filepath.Clean(e.mountPoint)
		if clean != mp && !strings.HasPrefix(clean, strings.TrimSuffix(mp, "/")+"/") {
			continue
		}
		if !found || len(mp) > len(best.mountPoint) {
			best, found = e, true
		}
	}
	return best, found
}

// diskClassForPath classifies the block device backing path as nvme, ssd, hdd,
// mmc, memory or unknown. It degrades to "unknown" whenever sysfs cannot
// answer.
func diskClassForPath(path string) string {
	if data, err := os.ReadFile("/proc/self/mountinfo"); err == nil {
		if m, ok := longestMountForPath(parseMountInfo(string(data)), path); ok {
			cls := diskClassFromMount(m)
			if cls != "unknown" {
				return cls
			}
		}
	}
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return "unknown"
	}
	major, minor := linuxDevMajorMinor(uint64(st.Dev))
	return diskClassFromSysfs("/sys", major, minor)
}

func diskClassFromMount(m mountEntry) string {
	switch m.fsType {
	case "tmpfs", "ramfs", "devtmpfs":
		return "memory"
	}
	if strings.HasPrefix(m.source, "/dev/") {
		dev := filepath.Base(m.source)
		return diskClassFromSysdevPath(dev)
	}
	return "unknown"
}

func diskClassFromSysdevPath(dev string) string {
	link := filepath.Join("/sys", "class", "block", dev)
	target, err := filepath.EvalSymlinks(link)
	if err != nil {
		return classifyDiskDevice(dev, "")
	}
	return walkForQueue(target)
}

func diskClassFromSysfs(sysfsRoot string, major, minor uint64) string {
	link := filepath.Join(sysfsRoot, "dev", "block", fmt.Sprintf("%d:%d", major, minor))
	target, err := filepath.EvalSymlinks(link)
	if err != nil {
		return "unknown"
	}
	return walkForQueue(target)
}

func walkForQueue(target string) string {
	cur := target
	for i := 0; i < 4; i++ {
		if data, err := os.ReadFile(filepath.Join(cur, "queue", "rotational")); err == nil {
			return classifyDiskDevice(filepath.Base(cur), string(data))
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return classifyDiskDevice(filepath.Base(target), "")
}
