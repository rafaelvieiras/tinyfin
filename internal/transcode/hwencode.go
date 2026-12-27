package transcode

import (
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// hardwareEncodePlan is the output encoder selection for one job (issue #84).
// The names are the ones jellyfin-ffmpeg exposes and the reference 12.2
// selects for the same accelerator/codec pair.
//
// Divergence DIV-60 (docs/13-divergences.md): the fallback, the device files
// and the system-memory frames kept between a hardware decoder and encoder
// are deliberate differences from the reference; see hardwareInputArgs and
// Manager.resolveHardwareEncode/fallbackHardwareEncode.
type hardwareEncodePlan struct {
	accelerator string
	encoder     string
	codec       string // h264, hevc or av1
}

// hardwareEncoderName maps an accelerator and output codec to the hardware
// encoder ffmpeg exposes. The codec pairs follow the operators' accelerator
// choices in the reference: h264 and hevc are supported by every accelerator
// except v4l2m2m (h264 only), while av1 is supported by nvenc, vaapi, qsv and
// amf only.
func hardwareEncoderName(accelerator, codec string) string {
	switch accelerator {
	case "nvenc":
		switch codec {
		case "h264":
			return "h264_nvenc"
		case "hevc":
			return "hevc_nvenc"
		case "av1":
			return "av1_nvenc"
		}
	case "vaapi":
		switch codec {
		case "h264":
			return "h264_vaapi"
		case "hevc":
			return "hevc_vaapi"
		case "av1":
			return "av1_vaapi"
		}
	case "qsv":
		switch codec {
		case "h264":
			return "h264_qsv"
		case "hevc":
			return "hevc_qsv"
		case "av1":
			return "av1_qsv"
		}
	case "amf":
		switch codec {
		case "h264":
			return "h264_amf"
		case "hevc":
			return "hevc_amf"
		case "av1":
			return "av1_amf"
		}
	case "rkmpp":
		switch codec {
		case "h264":
			return "h264_rkmpp"
		case "hevc":
			return "hevc_rkmpp"
		}
	case "videotoolbox":
		switch codec {
		case "h264":
			return "h264_videotoolbox"
		case "hevc":
			return "hevc_videotoolbox"
		}
	case "v4l2m2m":
		if codec == "h264" {
			return "h264_v4l2m2m"
		}
	}
	return ""
}

// hardwareEncodeSelection decides whether req uses a hardware encoder and
// which one. It is pure: Manager.Start checks the ffmpeg build and the device
// node per job (resolveHardwareEncode), so a feature the host lacks falls back
// to software instead of failing the request.
func hardwareEncodeSelection(req Request) (hardwareEncodePlan, bool) {
	if !req.Encoding.EnableHardwareEncoding {
		return hardwareEncodePlan{}, false
	}
	typ := normalizeHardwareAccelerationType(req.Encoding.HardwareAccelerationType)
	if typ == "" || typ == "none" {
		return hardwareEncodePlan{}, false
	}
	codec := strings.ToLower(strings.TrimSpace(req.VideoCodec))
	if codec != "h264" && codec != "hevc" && codec != "av1" {
		return hardwareEncodePlan{}, false
	}
	encoder := hardwareEncoderName(typ, codec)
	if encoder == "" {
		return hardwareEncodePlan{}, false
	}
	return hardwareEncodePlan{accelerator: typ, encoder: encoder, codec: codec}, true
}

// hardwarePresetNvenc maps the Transcoding page's preset names to NVENC's
// p1-p7 presets, measured on jellyfin 12.2: auto, veryfast, superfast and
// ultrafast are p1; faster p2, fast p3, medium p4, slow p5, slower p6 and
// veryslow p7.
func hardwarePresetNvenc(preset string) string {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "faster":
		return "p2"
	case "fast":
		return "p3"
	case "medium":
		return "p4"
	case "slow":
		return "p5"
	case "slower":
		return "p6"
	case "veryslow":
		return "p7"
	}
	return "p1"
}

// hardwarePresetQSV maps the preset for the QSV encoder: auto, superfast and
// ultrafast resolve to veryfast; the named presets pass through as the QSV
// encoder spells them.
func hardwarePresetQSV(preset string) string {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "", "auto", "ultrafast", "superfast", "veryfast":
		return "veryfast"
	case "veryslow", "slower", "slow", "medium", "fast", "faster":
		return strings.ToLower(strings.TrimSpace(preset))
	}
	return "veryfast"
}

// hardwareQualityAMF maps the preset names to the AMF quality presets:
// slower names select "quality", medium selects "balanced", and auto or any
// faster name selects "speed".
func hardwareQualityAMF(preset string) string {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "veryslow", "slower", "slow":
		return "quality"
	case "medium":
		return "balanced"
	}
	return "speed"
}

// hardwareLinearRate writes the bit-rate flags nvenc, vaapi, amf and v4l2m2m
// receive for an encode: the capped rate as the target, maxrate and twice it
// as the buffer.
func hardwareLinearRate(args []string, rate int) []string {
	return append(args, "-b:v", strconv.Itoa(rate), "-maxrate", strconv.Itoa(rate), "-bufsize", strconv.Itoa(rate*2))
}

// hardwareSegmentFrames is the GOP length for an encoder that is told its
// frame rate: the source's frame rate times the segment length, rounded to the
// nearest frame. 25 fps with 3 s segments gives 75 frames, 6 s gives 150, as
// measured on the reference. Zero means the request has no frame rate, and
// callers use -force_key_frames instead so the HLS segments still start on a
// key frame.
func hardwareSegmentFrames(req Request) int {
	if req.VideoSourceFrameRate <= 0 {
		return 0
	}
	seg := req.SegmentSeconds
	if seg <= 0 {
		seg = defaultSegmentSeconds
	}
	frames := int(math.Round(req.VideoSourceFrameRate * float64(seg)))
	if frames < 1 {
		return 1
	}
	return frames
}

func appendHardwareGOP(args []string, req Request) []string {
	if frames := hardwareSegmentFrames(req); frames > 0 {
		return append(args, "-g", strconv.Itoa(frames), "-keyint_min", strconv.Itoa(frames))
	}
	return args
}

func appendHardwareKeyFrames(args []string, req Request) []string {
	if frames := hardwareSegmentFrames(req); frames > 0 {
		return appendHardwareGOP(args, req)
	}
	return appendHardwareForceKeyFrames(args, req)
}

func appendHardwareForceKeyFrames(args []string, req Request) []string {
	seg := req.SegmentSeconds
	if seg <= 0 {
		seg = defaultSegmentSeconds
	}
	return append(args, "-force_key_frames", fmt.Sprintf("expr:gte(t,n_forced*%d)", seg))
}

func hardwareRate(req Request) int {
	return CapVideoBitrate(req.VideoBitrate, req.VideoSourceBitrate, req.VideoSourceCodec, req.VideoCodec, req.VideoSourceBitDepth)
}

func appendHardwareProfile(args []string, req Request, withLevel bool) []string {
	codec := strings.ToLower(strings.TrimSpace(req.VideoCodec))
	if codec != "h264" && codec != "hevc" {
		return args
	}
	if req.H264Profile != "" {
		args = append(args, "-profile:v", req.H264Profile)
	}
	if withLevel && req.H264Level != "" {
		args = append(args, "-level", req.H264Level)
	}
	return args
}

// hardwareVideoEncodeArgs builds the output-side encoder arguments of a
// hardware encode. The flags per encoder follow the command lines the
// reference 12.2 logs for the same page settings (docs/07): bit rate and GOP
// arguments, the per-encoder preset spelling and quality controls, the QSV
// low-power switch, and the tag/profile arguments the encoders accept.
func hardwareVideoEncodeArgs(req Request, plan hardwareEncodePlan) []string {
	rate := hardwareRate(req)
	args := []string{"-c:v", plan.encoder}
	switch plan.accelerator {
	case "nvenc":
		if plan.codec == "hevc" {
			args = append(args, "-tag:v", "hvc1")
		}
		args = append(args, "-preset", hardwarePresetNvenc(req.Encoding.Preset))
		if plan.codec == "hevc" || plan.codec == "av1" {
			args = append(args, "-spatial-aq", "1", "-aq-strength", "15")
		}
		args = hardwareLinearRate(args, rate)
		args = appendHardwareProfile(args, req, false)
		args = appendHardwareKeyFrames(args, req)
	case "vaapi":
		if plan.codec == "hevc" {
			args = append(args, "-tag:v", "hvc1")
		}
		args = append(args, "-rc_mode", "VBR")
		args = hardwareLinearRate(args, rate)
		args = appendHardwareProfile(args, req, false)
		if plan.codec == "h264" || plan.codec == "hevc" {
			args = append(args, "-sei", "-a53_cc")
		}
		args = appendHardwareForceKeyFrames(args, req)
	case "qsv":
		if plan.codec == "hevc" {
			args = append(args, "-tag:v", "hvc1")
		}
		lowPower := (plan.codec == "h264" && req.Encoding.EnableIntelLowPowerH264HwEncoder) ||
			(plan.codec == "hevc" && req.Encoding.EnableIntelLowPowerHevcHwEncoder)
		if lowPower {
			args = append(args, "-low_power", "1")
		}
		args = append(args, "-preset", hardwarePresetQSV(req.Encoding.Preset))
		if plan.codec == "h264" || plan.codec == "hevc" {
			args = append(args, "-mbbrc", "1")
		}
		// QSV's rate control buffers are wider than the other encoders' in
		// the reference 12.2 command line: maxrate is one bit above the
		// target, occupancy is twice it and bufsize four times. A zero target
		// is floored at 1000.
		b := rate
		if b < 1000 {
			b = 1000
		}
		args = append(args,
			"-b:v", strconv.Itoa(b),
			"-maxrate", strconv.Itoa(b+1),
			"-rc_init_occupancy", strconv.Itoa(b*2),
			"-bufsize", strconv.Itoa(b*4),
		)
		args = appendHardwareProfile(args, req, true)
		args = appendHardwareKeyFrames(args, req)
	case "amf":
		if plan.codec == "hevc" {
			args = append(args, "-tag:v", "hvc1")
		}
		args = append(args, "-quality", hardwareQualityAMF(req.Encoding.Preset))
		switch plan.codec {
		case "h264":
			args = append(args, "-vbaq", "1", "-rc", "cbr", "-qmin", "0", "-qmax", "32")
		case "hevc":
			args = append(args, "-vbaq", "1", "-header_insertion_mode", "gop", "-gops_per_idr", "1", "-rc", "cbr", "-qmin", "0", "-qmax", "32")
		case "av1":
			args = append(args, "-aq_mode", "caq", "-header_insertion_mode", "gop")
		}
		args = hardwareLinearRate(args, rate)
		args = appendHardwareProfile(args, req, true)
		if plan.codec == "hevc" {
			args = appendHardwareForceKeyFrames(args, req)
		}
		args = appendHardwareKeyFrames(args, req)
	case "v4l2m2m":
		args = hardwareLinearRate(args, rate)
		args = appendHardwareProfile(args, req, true)
		args = appendHardwareForceKeyFrames(args, req)
		args = appendHardwareGOP(args, req)
	case "rkmpp":
		if plan.codec == "hevc" {
			args = append(args, "-tag:v", "hvc1")
		}
		args = hardwareLinearRate(args, rate)
		args = appendHardwareKeyFrames(args, req)
	case "videotoolbox":
		if plan.codec == "hevc" {
			args = append(args, "-tag:v", "hvc1")
		}
		args = hardwareLinearRate(args, rate)
		args = appendHardwareKeyFrames(args, req)
	}
	return args
}

// hardwareVideoFormat is the final -vf fragment for a re-encoded picture:
// software keeps format=yuv420p; VAAPI uploads the system-memory frames with
// hwupload_vaapi; QSV takes nv12 frames and uploads internally.
func hardwareVideoFormat(req Request) string {
	plan, ok := hardwareEncodeSelection(req)
	if !ok {
		return "format=yuv420p"
	}
	switch plan.accelerator {
	case "vaapi":
		return "format=nv12,hwupload_vaapi"
	case "qsv":
		return "format=nv12"
	}
	return "format=yuv420p"
}

// qsvInitDeviceArgs is the qsv-on-vaapi device pair the QSV path initialises
// before the input. It is used by the decoder and by an encode-only job alike
// (the encoder needs the QSV device even when the input is decoded in
// software).
func qsvInitDeviceArgs(req Request) []string {
	return qsvInitDeviceArgsWithFilter(req, false)
}

// qsvInitDeviceArgsOpenCL initialises the same VAAPI/QSV pair plus the
// OpenCL device the tonemap_opencl filter uploads into, and makes OpenCL the
// filter hardware device (reference 12.2's QSV tone-map chain).
func qsvInitDeviceArgsOpenCL(req Request) []string {
	return qsvInitDeviceArgsWithFilter(req, true)
}

func qsvInitDeviceArgsWithFilter(req Request, openCL bool) []string {
	dev := strings.TrimSpace(req.Encoding.QsvDevice)
	var args []string
	if dev != "" {
		args = append(args, "-init_hw_device", "vaapi=va:"+dev+",driver=iHD")
	} else {
		args = append(args, "-init_hw_device", "vaapi=va:,vendor_id=0x8086,driver=iHD")
	}
	args = append(args, "-init_hw_device", "qsv=qs@va")
	if openCL {
		return append(args, "-init_hw_device", "opencl=ocl@va", "-filter_hw_device", "ocl")
	}
	return append(args, "-filter_hw_device", "qs")
}

func hasQSVInit(args []string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-init_hw_device" && strings.HasPrefix(args[i+1], "qsv=") {
			return true
		}
	}
	return false
}

func hasFlagValue(args []string, flag, value string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == value {
			return true
		}
	}
	return false
}

func hasFlag(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}

// hardwareInputArgs is the input-side part of the command line: the hardware
// decoder selected for the source plus the device initialisation a hardware
// encoder needs even when the input is decoded in software. Device flags that
// the decoder already wrote are not repeated.
func hardwareInputArgs(req Request) []string {
	args := hardwareDecodeArgs(req)
	toneMap, toneMapActive := toneMappingSelection(req)
	plan, ok := hardwareEncodeSelection(req)
	if !ok {
		return args
	}
	switch plan.accelerator {
	case "nvenc":
		if !hasFlagValue(args, "-init_hw_device", "cuda=cu:0") {
			args = append(args, "-init_hw_device", "cuda=cu:0", "-filter_hw_device", "cu")
		}
	case "qsv":
		if !hasQSVInit(args) {
			if toneMapActive && toneMap.kind == toneMapOpenCL {
				args = append(args, qsvInitDeviceArgsOpenCL(req)...)
			} else {
				args = append(args, qsvInitDeviceArgs(req)...)
			}
		}
	case "vaapi":
		if !hasFlag(args, "-vaapi_device") {
			if dev := strings.TrimSpace(req.Encoding.VaapiDevice); dev != "" {
				args = append(args, "-vaapi_device", dev)
			}
		}
		if toneMapActive && toneMap.kind == toneMapOpenCL && !hasFlagValue(args, "-init_hw_device", "opencl=ocl:0.0") {
			args = append(args, "-init_hw_device", "opencl=ocl:0.0", "-filter_hw_device", "ocl")
		}
	}
	return args
}

// hardwareEncodeDevice is the device the hardware encoder needs on Linux.
// It mirrors the decoder's per-accelerator device selection so a missing
// device node falls back to software before ffmpeg starts.
func hardwareEncodeDevice(req Request, accelerator string) (path, glob string, any []string) {
	switch accelerator {
	case "vaapi":
		path = strings.TrimSpace(req.Encoding.VaapiDevice)
		if path == "" {
			path = "/dev/dri/renderD128"
		}
	case "qsv":
		path = strings.TrimSpace(req.Encoding.QsvDevice)
		if path == "" {
			path = "/dev/dri/renderD128"
		}
	case "nvenc":
		any = []string{"/dev/nvidia0", "/dev/nvidiactl"}
	case "amf":
		glob = "/dev/dri/renderD*"
	case "rkmpp":
		path = "/dev/mpp_service"
	case "v4l2m2m":
		glob = "/dev/video*"
	}
	return path, glob, any
}

// hardwareEncoderUnavailable explains why the selected hardware encoder
// cannot be used on this host, or returns "" when it can. selected is false
// when the request does not ask for hardware encoding at all.
func (m *Manager) hardwareEncoderUnavailable(req Request) (reason string, selected bool) {
	plan, ok := hardwareEncodeSelection(req)
	if !ok {
		return "", false
	}
	_, _, encoders := m.hardwareSupport()
	if !encoders[plan.encoder] {
		return fmt.Sprintf("ffmpeg has no %s encoder", plan.encoder), true
	}
	if runtime.GOOS != "linux" {
		return "", true
	}
	path, glob, any := hardwareEncodeDevice(req, plan.accelerator)
	switch {
	case path != "":
		if _, err := os.Stat(path); err != nil {
			return fmt.Sprintf("device %s is not available", path), true
		}
	case glob != "":
		matches, _ := filepath.Glob(glob)
		if len(matches) == 0 {
			return fmt.Sprintf("no device matches %s", glob), true
		}
	case len(any) > 0:
		for _, p := range any {
			if _, err := os.Stat(p); err == nil {
				return "", true
			}
		}
		return fmt.Sprintf("no device node %s is available", strings.Join(any, " or ")), true
	}
	return "", true
}

// resolveHardwareEncode falls a selected hardware encoder back to software
// when ffmpeg lacks it or its device node is absent, logging the reason once
// per job. Hardware decoding is left selected: system-memory frames still
// feed the software encoder.
func (m *Manager) resolveHardwareEncode(sessionID string, req *Request) {
	reason, selected := m.hardwareEncoderUnavailable(*req)
	if !selected || reason == "" {
		return
	}
	typ := normalizeHardwareAccelerationType(req.Encoding.HardwareAccelerationType)
	log.Printf("transcode: session %s: %s hardware encoding unavailable (%s); falling back to software encoding", sessionID, typ, reason)
	req.Encoding.EnableHardwareEncoding = false
}
