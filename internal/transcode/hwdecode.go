package transcode

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// defaultHardwareDecodingCodecs is the HardwareDecodingCodecs default of a
// fresh encoding configuration (admin.config.R2).
var defaultHardwareDecodingCodecs = []string{"h264", "vc1"}

// hardwareCodecTypes is the codec x accelerator matrix the web client ships
// and the operator can select from (issue #83): the codecs of a source
// picture that each HardwareAccelerationType may decode in hardware. A codec
// absent from an accelerator's list decodes in software even when it is
// listed in HardwareDecodingCodecs.
var hardwareCodecTypes = map[string][]string{
	"h264":       {"amf", "nvenc", "qsv", "vaapi", "rkmpp", "videotoolbox", "v4l2m2m"},
	"hevc":       {"amf", "nvenc", "qsv", "vaapi", "rkmpp", "videotoolbox"},
	"mpeg1video": {"rkmpp"},
	"mpeg2video": {"amf", "nvenc", "qsv", "vaapi", "rkmpp"},
	"mpeg4":      {"nvenc", "rkmpp"},
	"vc1":        {"amf", "nvenc", "qsv", "vaapi"},
	"vp8":        {"nvenc", "qsv", "vaapi", "rkmpp", "videotoolbox"},
	"vp9":        {"amf", "nvenc", "qsv", "vaapi", "rkmpp", "videotoolbox"},
	"av1":        {"amf", "nvenc", "qsv", "vaapi", "rkmpp", "videotoolbox"},
}

// hardware10BitTypes and hardwareRExtTypes are the accelerators with a
// 10-bit HEVC/VP9 decoder and an HEVC range-extension decoder respectively.
var (
	hardware10BitTypes = []string{"amf", "nvenc", "qsv", "vaapi", "rkmpp"}
	hardwareRExtTypes  = []string{"nvenc", "qsv", "vaapi"}
)

// hardwareDecodePlan is the input decoder selection for one job.
type hardwareDecodePlan struct {
	accelerator string // canonical HardwareAccelerationType
	hwaccel     string // entry required from ffmpeg -hwaccels; "" for explicit-decoder-only paths
	// explicitDecoder is passed as an input-side -c:v (cuvid/qsv/v4l2m2m).
	explicitDecoder string
	// requiredDecoder is an entry that must exist in ffmpeg -decoders: the
	// explicit decoder, or the per-codec decoder an hwaccel framework uses
	// (amf). Empty when the generic codec decoder does the work (vaapi, cuda
	// enhanced, videotoolbox, rkmpp).
	requiredDecoder string
	// devicePath is a device node that must exist (on Linux) for the
	// accelerator to work; deviceGlob/deviceAny are alternative shapes.
	devicePath string
	deviceGlob string
	deviceAny  []string
}

func normalizeHardwareAccelerationType(v string) string {
	return strings.ToLower(strings.TrimSpace(v))
}

func normalizeHardwareCodec(codec string) string {
	codec = strings.ToLower(strings.TrimSpace(codec))
	switch codec {
	case "h265":
		return "hevc"
	case "mpeg1":
		return "mpeg1video"
	case "mpeg2":
		return "mpeg2video"
	}
	return codec
}

func hardwareCodecListed(codec string, configured []string) bool {
	if configured == nil {
		configured = defaultHardwareDecodingCodecs
	}
	for _, c := range configured {
		if normalizeHardwareCodec(c) == codec {
			return true
		}
	}
	return false
}

func containsString(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func hardwareAcceleratorSupportsCodec(accelerator, codec string) bool {
	return containsString(hardwareCodecTypes[codec], accelerator)
}

func hardwareAcceleratorSupports10Bit(accelerator string) bool {
	return containsString(hardware10BitTypes, accelerator)
}

func hardwareAcceleratorSupportsHEVCRext(accelerator string) bool {
	return containsString(hardwareRExtTypes, accelerator)
}

// isHEVCRextProfile reports whether an HEVC profile name names the range
// extension profiles (ffprobe's "Rext" and the Main 4:2:2/4:4:4 spellings).
func isHEVCRextProfile(profile string) bool {
	p := strings.ToLower(strings.TrimSpace(profile))
	return strings.Contains(p, "rext") || strings.Contains(p, "4:4:4") || strings.Contains(p, "4:2:2")
}

// isMain10Profile catches a 10-bit HEVC stream whose sample depth was not
// recorded separately but whose profile names it.
func isMain10Profile(profile string) bool {
	p := strings.ToLower(strings.TrimSpace(profile))
	return strings.Contains(p, "main 10") || strings.Contains(p, "main10")
}

// hardwareDecodeSelection decides whether req gets an input-side hardware
// decoder and which one. It is pure: availability of the device and the
// ffmpeg binary is checked per job in Manager.resolveHardwareDecode, so a
// missing device or decoder falls back to software instead of failing.
func hardwareDecodeSelection(req Request) (hardwareDecodePlan, bool) {
	typ := normalizeHardwareAccelerationType(req.Encoding.HardwareAccelerationType)
	if typ == "" || typ == "none" {
		return hardwareDecodePlan{}, false
	}
	// A copied or audio-only picture is never decoded: no input decoder flag.
	if req.VideoCodec == "" || req.VideoCodec == "copy" || req.VideoCodec == "none" {
		return hardwareDecodePlan{}, false
	}
	codec := normalizeHardwareCodec(req.VideoSourceCodec)
	if codec == "" {
		return hardwareDecodePlan{}, false
	}
	if !hardwareCodecListed(codec, req.Encoding.HardwareDecodingCodecs) {
		return hardwareDecodePlan{}, false
	}
	if !hardwareAcceleratorSupportsCodec(typ, codec) {
		return hardwareDecodePlan{}, false
	}

	profile := strings.TrimSpace(req.VideoSourceProfile)
	switch codec {
	case "hevc":
		if isHEVCRextProfile(profile) {
			if !hardwareAcceleratorSupportsHEVCRext(typ) {
				return hardwareDecodePlan{}, false
			}
			if req.VideoSourceBitDepth >= 12 {
				if !req.Encoding.EnableDecodingColorDepth12HevcRext {
					return hardwareDecodePlan{}, false
				}
			} else if !req.Encoding.EnableDecodingColorDepth10HevcRext {
				return hardwareDecodePlan{}, false
			}
		} else if req.VideoSourceBitDepth > 8 || isMain10Profile(profile) {
			if !hardwareAcceleratorSupports10Bit(typ) || !req.Encoding.EnableDecodingColorDepth10Hevc {
				return hardwareDecodePlan{}, false
			}
		}
	case "vp9":
		if req.VideoSourceBitDepth > 8 {
			if !hardwareAcceleratorSupports10Bit(typ) || !req.Encoding.EnableDecodingColorDepth10Vp9 {
				return hardwareDecodePlan{}, false
			}
		}
	}

	plan := hardwareDecodePlan{accelerator: typ}
	switch typ {
	case "vaapi":
		plan.hwaccel = "vaapi"
		plan.devicePath = strings.TrimSpace(req.Encoding.VaapiDevice)
		if plan.devicePath == "" {
			plan.devicePath = "/dev/dri/renderD128"
		}
	case "qsv":
		plan.devicePath = strings.TrimSpace(req.Encoding.QsvDevice)
		if plan.devicePath == "" {
			plan.devicePath = "/dev/dri/renderD128"
		}
		if req.Encoding.PreferSystemNativeHwDecoder {
			plan.hwaccel = "vaapi"
		} else {
			plan.hwaccel = "qsv"
			plan.explicitDecoder = codec + "_qsv"
			plan.requiredDecoder = plan.explicitDecoder
		}
	case "nvenc":
		plan.hwaccel = "cuda"
		if !req.Encoding.EnableEnhancedNvdecDecoder {
			plan.explicitDecoder = codec + "_cuvid"
			plan.requiredDecoder = plan.explicitDecoder
		}
		plan.deviceAny = []string{"/dev/nvidia0", "/dev/nvidiactl"}
	case "amf":
		plan.hwaccel = "amf"
		plan.requiredDecoder = codec + "_amf"
		plan.deviceGlob = "/dev/dri/renderD*"
	case "rkmpp":
		plan.hwaccel = "rkmpp"
		plan.devicePath = "/dev/mpp_service"
	case "videotoolbox":
		plan.hwaccel = "videotoolbox"
	case "v4l2m2m":
		plan.explicitDecoder = codec + "_v4l2m2m"
		plan.requiredDecoder = plan.explicitDecoder
		plan.deviceGlob = "/dev/video*"
	default:
		return hardwareDecodePlan{}, false
	}
	return plan, true
}

// hardwareDecodeArgs is the input-side decoder part of a transcode command
// line (everything before the input -i). The frames are left for ffmpeg to
// download into system memory (no -hwaccel_output_format), so the existing
// software filters and encoder keep working until the hardware encoder
// path (issue #84) takes over.
func hardwareDecodeArgs(req Request) []string {
	plan, ok := hardwareDecodeSelection(req)
	if !ok {
		return nil
	}
	switch plan.accelerator {
	case "vaapi":
		var args []string
		if dev := strings.TrimSpace(req.Encoding.VaapiDevice); dev != "" {
			args = append(args, "-vaapi_device", dev)
		}
		return append(args, "-hwaccel", "vaapi", "-noautorotate")
	case "qsv":
		toneMap, toneMapActive := toneMappingSelection(req)
		args := qsvInitDeviceArgs(req)
		if toneMapActive && toneMap.kind == toneMapOpenCL {
			args = qsvInitDeviceArgsOpenCL(req)
		}
		if req.Encoding.PreferSystemNativeHwDecoder {
			if toneMapActive && toneMap.kind == toneMapVPP {
				return append(args, "-hwaccel", "vaapi", "-hwaccel_output_format", "vaapi", "-noautorotate")
			}
			return append(args, "-hwaccel", "vaapi", "-noautorotate")
		}
		return append(args, "-hwaccel", "qsv", "-noautorotate", "-c:v", plan.explicitDecoder)
	case "nvenc":
		args := []string{"-init_hw_device", "cuda=cu:0", "-filter_hw_device", "cu", "-hwaccel", "cuda", "-noautorotate"}
		if req.Encoding.EnableEnhancedNvdecDecoder {
			return append(args, "-hwaccel_flags", "+unsafe_output", "-threads", "1")
		}
		return append(args, "-c:v", plan.explicitDecoder)
	case "amf":
		return []string{"-hwaccel", "amf", "-noautorotate"}
	case "rkmpp":
		return []string{"-hwaccel", "rkmpp", "-noautorotate"}
	case "videotoolbox":
		return []string{"-hwaccel", "videotoolbox", "-noautorotate"}
	case "v4l2m2m":
		return []string{"-c:v", plan.explicitDecoder, "-noautorotate"}
	}
	return nil
}

// hardwareSupport probes the configured ffmpeg once for the hwaccel names,
// video decoder names and video encoder names it carries. An error yields
// empty sets, which makes the job fall back to software (the normal Start then
// reports the binary problem as it always did).
func (m *Manager) hardwareSupport() (hwaccels, decoders, encoders map[string]bool) {
	m.hwOnce.Do(func() {
		m.hwaccels = map[string]bool{}
		m.decoders = map[string]bool{}
		m.hwEncoders = map[string]bool{}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, m.cfg.ffmpegPath(), "-hide_banner", "-hwaccels").CombinedOutput(); err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				fields := strings.Fields(line)
				if len(fields) > 0 && !strings.HasPrefix(fields[0], "Hardware") {
					m.hwaccels[strings.ToLower(fields[0])] = true
				}
			}
		}
		if out, err := exec.CommandContext(ctx, m.cfg.ffmpegPath(), "-hide_banner", "-decoders").CombinedOutput(); err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				fields := strings.Fields(line)
				if len(fields) > 1 && strings.HasPrefix(fields[0], "V") {
					m.decoders[strings.ToLower(fields[1])] = true
				}
			}
		}
		if out, err := exec.CommandContext(ctx, m.cfg.ffmpegPath(), "-hide_banner", "-encoders").CombinedOutput(); err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				fields := strings.Fields(line)
				if len(fields) > 1 && strings.HasPrefix(fields[0], "V") {
					m.hwEncoders[strings.ToLower(fields[1])] = true
				}
			}
		}
	})
	return m.hwaccels, m.decoders, m.hwEncoders
}

// hardwareUnavailable explains why a selected hardware decoder cannot be used
// on this host, or returns "" when it can. It returns selected=false when the
// request is not asking for hardware decoding at all.
func (m *Manager) hardwareUnavailable(req Request) (reason string, selected bool) {
	plan, ok := hardwareDecodeSelection(req)
	if !ok {
		return "", false
	}
	hwaccels, decoders, _ := m.hardwareSupport()
	if plan.hwaccel != "" && !hwaccels[plan.hwaccel] {
		return fmt.Sprintf("ffmpeg has no %s hwaccel", plan.hwaccel), true
	}
	if plan.requiredDecoder != "" && !decoders[plan.requiredDecoder] {
		return fmt.Sprintf("ffmpeg has no %s decoder", plan.requiredDecoder), true
	}
	if runtime.GOOS != "linux" {
		return "", true
	}
	switch {
	case plan.devicePath != "":
		if _, err := os.Stat(plan.devicePath); err != nil {
			return fmt.Sprintf("device %s is not available", plan.devicePath), true
		}
	case plan.deviceGlob != "":
		matches, _ := filepath.Glob(plan.deviceGlob)
		if len(matches) == 0 {
			return fmt.Sprintf("no device matches %s", plan.deviceGlob), true
		}
	case len(plan.deviceAny) > 0:
		for _, p := range plan.deviceAny {
			if _, err := os.Stat(p); err == nil {
				return "", true
			}
		}
		return fmt.Sprintf("no device node %s is available", strings.Join(plan.deviceAny, " or ")), true
	}
	return "", true
}

// resolveHardwareDecode falls a selected hardware decoder back to software
// when the host's device or ffmpeg lacks it, logging the reason once per job
// (Manager.Start runs once per job; segment requests reuse the job).
func (m *Manager) resolveHardwareDecode(sessionID string, req *Request) {
	reason, selected := m.hardwareUnavailable(*req)
	if !selected || reason == "" {
		return
	}
	typ := normalizeHardwareAccelerationType(req.Encoding.HardwareAccelerationType)
	log.Printf("transcode: session %s: %s hardware decoding unavailable (%s); falling back to software", sessionID, typ, reason)
	req.Encoding.HardwareAccelerationType = "none"
}
