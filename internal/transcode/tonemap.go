package transcode

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"
)

// Tone mapping (issue #85) turns an HDR source picture into the SDR picture
// an HLS transcode delivers. The decision layer marks the source HDR and the
// target SDR (Request.VideoSourceHDR/VideoTargetSDR); this file builds the
// filter chain the reference 12.2 writes for the same page settings:
//
//   - software tonemapx (SANm: the jellyfin-ffmpeg SIMD tonemapper) for a
//     software encoder and for the accelerators without a hardware tone-map
//     filter;
//   - tonemap_cuda after hwupload for an NVENC encoder;
//   - tonemap_opencl after hwupload for a VAAPI or QSV encoder;
//   - VAAPI procamp + tonemap_vaapi for QSV VPP (when hardware decoding is
//     active and EnableVppTonemapping is set);
//   - VideoToolbox on macOS when EnableVideoToolboxTonemapping is set.
//
// A deployment that leaves EnableTonemapping false keeps the exact filter
// chain it wrote before this feature existed (`DIV-61`).

type toneMappingKind int

const (
	toneMapSoftware toneMappingKind = iota
	toneMapCUDA
	toneMapOpenCL
	toneMapVPP
	toneMapVideoToolbox
)

type toneMappingPlan struct {
	kind           toneMappingKind
	accelerator    string
	hardwareEncode bool
}

// normalizeToneMappingAlgorithm lowercases a configured algorithm name and
// applies the page's default (bt2390) when empty.
func toneMappingAlgorithm(req Request) string {
	a := strings.ToLower(strings.TrimSpace(req.Encoding.TonemappingAlgorithm))
	if a == "" {
		return "bt2390"
	}
	return a
}

// toneMappingMode returns the tonemap_mode option value, or "" for auto.
func toneMappingMode(req Request) string {
	m := strings.ToLower(strings.TrimSpace(req.Encoding.TonemappingMode))
	if m == "" || m == "auto" {
		return ""
	}
	return m
}

// toneMappingRange returns range=tv/pc, or "" when the setting is auto.
func toneMappingRange(req Request) string {
	r := strings.ToLower(strings.TrimSpace(req.Encoding.TonemappingRange))
	if r == "" || r == "auto" {
		return ""
	}
	return r
}

func formatToneMapFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// toneMappingSelection decides whether this job tone maps and which filter
// family it uses. It is pure; Manager.Start's existing hardware preflight
// disables a missing accelerator before the command line is built (issues
// #83/#84), so a host without a device falls back to software here too.
func toneMappingSelection(req Request) (toneMappingPlan, bool) {
	if !req.Encoding.EnableTonemapping || !req.VideoSourceHDR || !req.VideoTargetSDR {
		return toneMappingPlan{}, false
	}
	switch strings.ToLower(strings.TrimSpace(req.VideoCodec)) {
	case "", "copy", "none":
		return toneMappingPlan{}, false
	}
	// A burned-in subtitle is rendered in software (libass/overlay) after
	// the colour conversion; keeping the software tonemapper there composes
	// with the existing overlay graph without hardware frames in the middle.
	if req.Subtitle != nil {
		return toneMappingPlan{kind: toneMapSoftware}, true
	}
	typ := normalizeHardwareAccelerationType(req.Encoding.HardwareAccelerationType)
	_, hasHardwareEncode := hardwareEncodeSelection(req)
	if hasHardwareEncode {
		switch typ {
		case "nvenc":
			return toneMappingPlan{kind: toneMapCUDA, accelerator: typ, hardwareEncode: true}, true
		case "vaapi":
			return toneMappingPlan{kind: toneMapOpenCL, accelerator: typ, hardwareEncode: true}, true
		case "qsv":
			if req.Encoding.EnableVppTonemapping && qsvVPPAvailable(req) {
				return toneMappingPlan{kind: toneMapVPP, accelerator: typ, hardwareEncode: true}, true
			}
			return toneMappingPlan{kind: toneMapOpenCL, accelerator: typ, hardwareEncode: true}, true
		case "videotoolbox":
			if req.Encoding.EnableVideoToolboxTonemapping && runtime.GOOS == "darwin" {
				return toneMappingPlan{kind: toneMapVideoToolbox, accelerator: typ, hardwareEncode: true}, true
			}
			return toneMappingPlan{kind: toneMapSoftware}, true
		}
	}
	// QSV VPP also works with a software encoder when the decoder side
	// provides VAAPI frames (reference 12.2 does this with hardware
	// decoding on and hardware encoding off).
	if typ == "qsv" && req.Encoding.EnableVppTonemapping && qsvVPPAvailable(req) {
		return toneMappingPlan{kind: toneMapVPP, accelerator: typ}, true
	}
	return toneMappingPlan{kind: toneMapSoftware}, true
}

// qsvVPPAvailable reports whether the QSV VPP tone-map path can use hardware
// decoded VAAPI frames for this job. The reference only writes the VPP chain
// when the source codec is enabled for hardware decoding; without it the
// caller falls back to the OpenCL family.
func qsvVPPAvailable(req Request) bool {
	if req.Interlaced || !req.Encoding.PreferSystemNativeHwDecoder {
		return false
	}
	plan, ok := hardwareDecodeSelection(req)
	return ok && plan.accelerator == "qsv"
}

// toneMapSourceColors returns the colour tags the setparams filter carries
// before the tone-mapping filter. The reference uses the source picture's
// own declared values; when a tag is missing it defaults by transfer.
func toneMapSourceColors(req Request) (primaries, transfer, space string) {
	primaries = strings.ToLower(strings.TrimSpace(req.VideoSourceColorPrimaries))
	transfer = strings.ToLower(strings.TrimSpace(req.VideoSourceColorTransfer))
	space = strings.ToLower(strings.TrimSpace(req.VideoSourceColorSpace))
	if primaries == "" {
		if transfer == "smpte2084" || transfer == "arib-std-b67" {
			primaries = "bt2020"
		} else {
			primaries = "bt709"
		}
	}
	if transfer == "" {
		transfer = "bt709"
	}
	if space == "" {
		if transfer == "smpte2084" || transfer == "arib-std-b67" {
			space = "bt2020nc"
		} else {
			space = "bt709"
		}
	}
	return primaries, transfer, space
}

func setParamsFilter(primaries, transfer, space string) string {
	return "setparams=color_primaries=" + primaries + ":color_trc=" + transfer + ":colorspace=" + space
}

// toneMapFilter is the filter segment that converts HDR to SDR for plan.
func toneMapFilter(req Request, plan toneMappingPlan) string {
	algo := toneMappingAlgorithm(req)
	mode := toneMappingMode(req)
	rang := toneMappingRange(req)
	desat := formatToneMapFloat(req.Encoding.TonemappingDesat)
	peak := formatToneMapFloat(req.Encoding.TonemappingPeak)
	param := formatToneMapFloat(req.Encoding.TonemappingParam)

	switch plan.kind {
	case toneMapCUDA:
		b := "format=p010le,hwupload=derive_device=cuda,tonemap_cuda=" + gpuToneMapParams(algo, peak, desat, mode, param, rang, "yuv420p")
		return b
	case toneMapOpenCL:
		b := "format=yuv420p10le,hwupload=derive_device=opencl,tonemap_opencl=" + gpuToneMapParams(algo, peak, desat, mode, param, rang, "nv12")
		if plan.accelerator == "vaapi" {
			return b + ",hwdownload,format=nv12,hwupload_vaapi"
		}
		return b + ",hwdownload,format=nv12"
	case toneMapVPP:
		brightness := formatToneMapFloat(req.Encoding.VppTonemappingBrightness)
		procamp := "procamp_vaapi=b=" + brightness
		if req.Encoding.VppTonemappingContrast != 1 {
			procamp += ":c=" + formatToneMapFloat(req.Encoding.VppTonemappingContrast)
		}
		chain := procamp + ",tonemap_vaapi=format=nv12:p=bt709:t=bt709:m=bt709:extra_hw_frames=32"
		if plan.hardwareEncode {
			return chain + ",hwmap=derive_device=qsv,format=qsv"
		}
		return chain + ",hwmap=mode=read,format=nv12"
	case toneMapVideoToolbox:
		return "tonemap_videotoolbox=" + gpuToneMapParams(algo, peak, desat, mode, param, rang, "yuv420p")
	}
	s := "tonemapx=tonemap=" + algo + ":desat=" + desat + ":peak=" + peak +
		":t=bt709:m=bt709:p=bt709:format=yuv420p"
	if req.Encoding.TonemappingParam != 0 {
		s += ":param=" + param
	}
	if rang != "" {
		s += ":range=" + rang
	}
	return s
}

func gpuToneMapParams(algo, peak, desat, mode, param, rang, format string) string {
	s := "format=" + format + ":p=bt709:t=bt709:m=bt709:tonemap=" + algo +
		":peak=" + peak + ":desat=" + desat
	if mode != "" {
		s += ":tonemap_mode=" + mode
	}
	if param != "0" {
		s += ":param=" + param
	}
	if rang != "" {
		s += ":range=" + rang
	}
	return s
}

// vppScaleFilter is the hardware scaler of the QSV VPP path: the VPP chain
// works on VAAPI frames, so a resize is scale_vaapi rather than the software
// scale filter. No limit writes no scaler, as the reference does.
func vppScaleFilter(req Request) string {
	if req.MaxWidth <= 0 && req.MaxHeight <= 0 {
		return ""
	}
	w, h := req.outputSize()
	if w <= 0 || h <= 0 {
		return ""
	}
	return fmt.Sprintf("scale_vaapi=w=%d:h=%d:extra_hw_frames=24", w, h)
}
