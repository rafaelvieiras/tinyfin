package transcode

import (
	"runtime"
	"strings"
	"testing"
)

func toneMapBaseRequest() Request {
	enc := defaultHWEncoding()
	enc.EnableTonemapping = true
	enc.EnableHardwareEncoding = true
	enc.TonemappingAlgorithm = "bt2390"
	enc.TonemappingMode = "auto"
	enc.TonemappingRange = "auto"
	enc.TonemappingPeak = 100
	enc.VppTonemappingBrightness = 16
	enc.VppTonemappingContrast = 1
	return Request{
		InputPath:                 "/media/hdr.mkv",
		VideoCodec:                "h264",
		AudioCodec:                "copy",
		Container:                 "ts",
		SegmentSeconds:            3,
		VideoSourceCodec:          "hevc",
		VideoSourceBitDepth:       10,
		VideoSourceFrameRate:      25,
		VideoSourceHDR:            true,
		VideoTargetSDR:            true,
		VideoSourceColorPrimaries: "bt2020",
		VideoSourceColorTransfer:  "smpte2084",
		VideoSourceColorSpace:     "bt2020nc",
		SourceWidth:               320,
		SourceHeight:              240,
		Encoding:                  enc,
	}
}

func filterValue(t *testing.T, args []string) string {
	t.Helper()
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-vf" {
			return args[i+1]
		}
	}
	t.Fatalf("no -vf in %#v", args)
	return ""
}

func requireContainsAll(t *testing.T, args []string, wants ...string) {
	t.Helper()
	joined := strings.Join(args, "\x00")
	for _, want := range wants {
		if !strings.Contains(joined, want) {
			t.Errorf("args missing %q: %#v", want, args)
		}
	}
}

func TestToneMappingSoftwareFilterChain(t *testing.T) {
	const (
		setup = "setparams=color_primaries=bt2020:color_trc=smpte2084:colorspace=bt2020nc"
		scale = `scale=trunc(min(max(iw\,ih*a)\,min(320\,240*a))/2)*2:trunc(min(max(iw/a\,ih)\,min(320/a\,240))/2)*2`
	)
	algorithms := []string{"none", "clip", "linear", "gamma", "reinhard", "hable", "mobius", "bt2390"}
	for _, algo := range algorithms {
		t.Run(algo, func(t *testing.T) {
			req := toneMapBaseRequest()
			req.Encoding.TonemappingAlgorithm = algo
			got := filterValue(t, buildArgs(req))
			want := setup + "," + scale + ",tonemapx=tonemap=" + algo + ":desat=0:peak=100:t=bt709:m=bt709:p=bt709:format=yuv420p"
			if got != want {
				t.Fatalf("vf:\n got %q\nwant %q", got, want)
			}
		})
	}

	req := toneMapBaseRequest()
	req.Encoding.TonemappingAlgorithm = "mobius"
	req.Encoding.TonemappingMode = "rgb"
	req.Encoding.TonemappingRange = "pc"
	req.Encoding.TonemappingDesat = 2
	req.Encoding.TonemappingPeak = 90
	req.Encoding.TonemappingParam = 0.5
	want := setup + "," + scale + ",tonemapx=tonemap=mobius:desat=2:peak=90:t=bt709:m=bt709:p=bt709:format=yuv420p:param=0.5:range=pc"
	if got := filterValue(t, buildArgs(req)); got != want {
		t.Fatalf("vf:\n got %q\nwant %q", got, want)
	}

	// TonemappingMode is not an option of the software tonemapx filter;
	// TonemappingRange auto emits no range option and a zero param emits no
	// param option.
	req = toneMapBaseRequest()
	req.Encoding.TonemappingMode = "itp"
	req.Encoding.TonemappingRange = "auto"
	req.Encoding.TonemappingParam = 0
	want = setup + "," + scale + ",tonemapx=tonemap=bt2390:desat=0:peak=100:t=bt709:m=bt709:p=bt709:format=yuv420p"
	if got := filterValue(t, buildArgs(req)); got != want {
		t.Fatalf("software vf must ignore mode and omit auto range / zero param:\n got %q\nwant %q", got, want)
	}
	if strings.Contains(filterValue(t, buildArgs(req)), "tonemap_mode") {
		t.Fatal("software tonemapx must not write tonemap_mode")
	}
}

func TestToneMappingNotApplied(t *testing.T) {
	const baseline = "setparams=color_primaries=bt709:color_trc=bt709:colorspace=bt709"
	const scale = `scale=trunc(min(max(iw\,ih*a)\,min(320\,240*a))/2)*2:trunc(min(max(iw/a\,ih)\,min(320/a\,240))/2)*2`
	want := baseline + "," + scale + ",format=yuv420p"
	cases := []struct {
		name string
		edit func(*Request)
	}{
		{"source SDR", func(r *Request) {
			r.VideoSourceHDR = false
			r.VideoSourceColorTransfer = "bt709"
			r.VideoSourceColorPrimaries = "bt709"
			r.VideoSourceColorSpace = "bt709"
		}},
		{"target HDR", func(r *Request) { r.VideoTargetSDR = false }},
		{"setting off", func(r *Request) { r.Encoding.EnableTonemapping = false }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := toneMapBaseRequest()
			tc.edit(&req)
			got := filterValue(t, buildArgs(req))
			if got != want {
				t.Fatalf("vf:\n got %q\nwant %q", got, want)
			}
			if strings.Contains(got, "tonemap") {
				t.Fatalf("tone mapping written when it must not be: %q", got)
			}
			if strings.Contains(got, "bt2020") {
				t.Fatalf("source HDR colors leaked into non-tone-mapped chain: %q", got)
			}
		})
	}
	req := toneMapBaseRequest()
	req.VideoCodec = "copy"
	if args := buildArgs(req); strings.Contains(strings.Join(args, " "), "tonemap") {
		t.Fatalf("copied video got a tone-map filter: %#v", args)
	}
}

func TestToneMappingNVENCChain(t *testing.T) {
	const (
		setup = "setparams=color_primaries=bt2020:color_trc=smpte2084:colorspace=bt2020nc"
		scale = `scale=trunc(min(max(iw\,ih*a)\,min(320\,240*a))/2)*2:trunc(min(max(iw/a\,ih)\,min(320/a\,240))/2)*2`
	)
	for _, algo := range []string{"none", "clip", "linear", "gamma", "reinhard", "hable", "mobius", "bt2390"} {
		t.Run(algo, func(t *testing.T) {
			req := toneMapBaseRequest()
			req.Encoding.HardwareAccelerationType = "nvenc"
			req.Encoding.TonemappingAlgorithm = algo
			args := buildArgs(req)
			want := setup + "," + scale + ",format=p010le,hwupload=derive_device=cuda,tonemap_cuda=format=yuv420p:p=bt709:t=bt709:m=bt709:tonemap=" + algo + ":peak=100:desat=0"
			if got := filterValue(t, args); got != want {
				t.Fatalf("vf:\n got %q\nwant %q", got, want)
			}
			requireContainsAll(t, args, "-c:v", "h264_nvenc", "-init_hw_device", "cuda=cu:0", "-filter_hw_device", "cu")
		})
	}

	req := toneMapBaseRequest()
	req.Encoding.HardwareAccelerationType = "nvenc"
	req.Encoding.TonemappingAlgorithm = "mobius"
	req.Encoding.TonemappingMode = "rgb"
	req.Encoding.TonemappingRange = "pc"
	req.Encoding.TonemappingDesat = 2
	req.Encoding.TonemappingPeak = 90
	req.Encoding.TonemappingParam = 0.5
	want := setup + "," + scale + ",format=p010le,hwupload=derive_device=cuda,tonemap_cuda=format=yuv420p:p=bt709:t=bt709:m=bt709:tonemap=mobius:peak=90:desat=2:tonemap_mode=rgb:param=0.5:range=pc"
	if got := filterValue(t, buildArgs(req)); got != want {
		t.Fatalf("nvenc vf:\n got %q\nwant %q", got, want)
	}

	// TonemappingMode auto is omitted; non-auto values use tonemap_mode.
	for _, mode := range []string{"max", "rgb", "lum", "itp"} {
		req := toneMapBaseRequest()
		req.Encoding.HardwareAccelerationType = "nvenc"
		req.Encoding.TonemappingMode = mode
		if got := filterValue(t, buildArgs(req)); !strings.Contains(got, ":tonemap_mode="+mode) {
			t.Errorf("mode %s not written: %q", mode, got)
		}
	}
	req = toneMapBaseRequest()
	req.Encoding.HardwareAccelerationType = "nvenc"
	req.Encoding.TonemappingMode = "auto"
	if got := filterValue(t, buildArgs(req)); strings.Contains(got, "tonemap_mode") {
		t.Errorf("auto mode must be omitted: %q", got)
	}
}

func TestToneMappingVAAPIChain(t *testing.T) {
	req := toneMapBaseRequest()
	req.Encoding.HardwareAccelerationType = "vaapi"
	req.Encoding.VaapiDevice = "/dev/dri/renderD128"
	req.Encoding.TonemappingAlgorithm = "mobius"
	req.Encoding.TonemappingMode = "lum"
	req.Encoding.TonemappingRange = "tv"
	req.Encoding.TonemappingDesat = 2
	req.Encoding.TonemappingPeak = 90
	req.Encoding.TonemappingParam = 0.5
	args := buildArgs(req)
	want := `setparams=color_primaries=bt2020:color_trc=smpte2084:colorspace=bt2020nc,scale=trunc(min(max(iw\,ih*a)\,min(320\,240*a))/2)*2:trunc(min(max(iw/a\,ih)\,min(320/a\,240))/2)*2,format=yuv420p10le,hwupload=derive_device=opencl,tonemap_opencl=format=nv12:p=bt709:t=bt709:m=bt709:tonemap=mobius:peak=90:desat=2:tonemap_mode=lum:param=0.5:range=tv,hwdownload,format=nv12,hwupload_vaapi`
	if got := filterValue(t, args); got != want {
		t.Fatalf("vaapi vf:\n got %q\nwant %q", got, want)
	}
	requireContainsAll(t, args, "-c:v", "h264_vaapi", "-vaapi_device", "/dev/dri/renderD128", "-init_hw_device", "opencl=ocl:0.0", "-filter_hw_device", "ocl")
}

func TestToneMappingQSVChain(t *testing.T) {
	t.Run("opencl", func(t *testing.T) {
		req := toneMapBaseRequest()
		req.Encoding.HardwareAccelerationType = "qsv"
		req.Encoding.EnableVppTonemapping = false
		req.Encoding.TonemappingAlgorithm = "hable"
		req.Encoding.TonemappingMode = "max"
		args := buildArgs(req)
		want := `setparams=color_primaries=bt2020:color_trc=smpte2084:colorspace=bt2020nc,scale=trunc(min(max(iw\,ih*a)\,min(320\,240*a))/2)*2:trunc(min(max(iw/a\,ih)\,min(320/a\,240))/2)*2,format=yuv420p10le,hwupload=derive_device=opencl,tonemap_opencl=format=nv12:p=bt709:t=bt709:m=bt709:tonemap=hable:peak=100:desat=0:tonemap_mode=max,hwdownload,format=nv12`
		if got := filterValue(t, args); got != want {
			t.Fatalf("qsv opencl vf:\n got %q\nwant %q", got, want)
		}
		requireContainsAll(t, args, "-c:v", "h264_qsv", "-init_hw_device", "opencl=ocl@va", "-filter_hw_device", "ocl")
	})

	t.Run("vpp hardware encode", func(t *testing.T) {
		req := toneMapBaseRequest()
		req.Encoding.HardwareAccelerationType = "qsv"
		req.Encoding.EnableVppTonemapping = true
		req.Encoding.HardwareDecodingCodecs = []string{"h264", "hevc", "vc1"}
		req.Encoding.VppTonemappingBrightness = 20
		req.Encoding.VppTonemappingContrast = 2
		args := buildArgs(req)
		want := `setparams=color_primaries=bt2020:color_trc=smpte2084:colorspace=bt2020nc,procamp_vaapi=b=20:c=2,tonemap_vaapi=format=nv12:p=bt709:t=bt709:m=bt709:extra_hw_frames=32,hwmap=derive_device=qsv,format=qsv`
		if got := filterValue(t, args); got != want {
			t.Fatalf("qsv vpp vf:\n got %q\nwant %q", got, want)
		}
		requireContainsAll(t, args, "-c:v", "h264_qsv", "-hwaccel", "vaapi", "-hwaccel_output_format", "vaapi", "-filter_hw_device", "qs")
	})

	t.Run("vpp scale and software encode", func(t *testing.T) {
		req := toneMapBaseRequest()
		req.Encoding.HardwareAccelerationType = "qsv"
		req.Encoding.EnableHardwareEncoding = false
		req.Encoding.EnableVppTonemapping = true
		req.Encoding.HardwareDecodingCodecs = []string{"h264", "hevc", "vc1"}
		req.Encoding.VppTonemappingContrast = 1
		req.MaxWidth = 200
		args := buildArgs(req)
		want := `setparams=color_primaries=bt2020:color_trc=smpte2084:colorspace=bt2020nc,scale_vaapi=w=200:h=150:extra_hw_frames=24,procamp_vaapi=b=16,tonemap_vaapi=format=nv12:p=bt709:t=bt709:m=bt709:extra_hw_frames=32,hwmap=mode=read,format=nv12`
		if got := filterValue(t, args); got != want {
			t.Fatalf("qsv vpp sw vf:\n got %q\nwant %q", got, want)
		}
		requireContainsAll(t, args, "-c:v", "libx264", "-hwaccel", "vaapi", "-hwaccel_output_format", "vaapi")
	})

	t.Run("vpp without hardware decode falls back to opencl", func(t *testing.T) {
		req := toneMapBaseRequest()
		req.Encoding.HardwareAccelerationType = "qsv"
		req.Encoding.EnableVppTonemapping = true
		req.Encoding.HardwareDecodingCodecs = []string{"h264", "vc1"}
		args := buildArgs(req)
		if got := filterValue(t, args); !strings.Contains(got, "tonemap_opencl=") || strings.Contains(got, "tonemap_vaapi") {
			t.Fatalf("qsv vpp without hw decode should use opencl: %q", got)
		}
	})
}

func TestToneMappingOtherAcceleratorsUseSoftwareFilter(t *testing.T) {
	for _, typ := range []string{"amf", "rkmpp", "v4l2m2m"} {
		t.Run(typ, func(t *testing.T) {
			req := toneMapBaseRequest()
			req.Encoding.HardwareAccelerationType = typ
			got := filterValue(t, buildArgs(req))
			if !strings.Contains(got, "tonemapx=") || strings.Contains(got, "tonemap_cuda") || strings.Contains(got, "tonemap_opencl") {
				t.Fatalf("%s should use software tonemapx: %q", typ, got)
			}
		})
	}
}
func TestToneMappingVAAPIAlgorithms(t *testing.T) {
	for _, algo := range []string{"none", "clip", "linear", "gamma", "reinhard", "hable", "mobius", "bt2390"} {
		t.Run(algo, func(t *testing.T) {
			req := toneMapBaseRequest()
			req.Encoding.HardwareAccelerationType = "vaapi"
			req.Encoding.TonemappingAlgorithm = algo
			got := filterValue(t, buildArgs(req))
			if !strings.Contains(got, "tonemap_opencl=format=nv12:p=bt709:t=bt709:m=bt709:tonemap="+algo+":peak=100:desat=0") {
				t.Fatalf("vaapi filter chain for %s: %q", algo, got)
			}
		})
	}
}

func TestToneMappingVideoToolboxChain(t *testing.T) {
	req := toneMapBaseRequest()
	req.Encoding.HardwareAccelerationType = "videotoolbox"
	req.Encoding.EnableVideoToolboxTonemapping = true
	req.Encoding.TonemappingAlgorithm = "mobius"
	req.Encoding.TonemappingMode = "rgb"
	got := filterValue(t, buildArgs(req))
	if runtime.GOOS == "darwin" {
		want := "tonemap_videotoolbox=format=yuv420p:p=bt709:t=bt709:m=bt709:tonemap=mobius:peak=100:desat=0:tonemap_mode=rgb"
		if !strings.Contains(got, want) {
			t.Fatalf("videotoolbox chain: %q, want %q", got, want)
		}
		return
	}
	if !strings.Contains(got, "tonemapx=tonemap=mobius") || strings.Contains(got, "tonemap_videotoolbox") {
		t.Fatalf("videotoolbox on non-darwin must use the software chain: %q", got)
	}
}
