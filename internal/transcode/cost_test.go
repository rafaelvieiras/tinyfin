package transcode

import "testing"

func TestEstimateCostChargesGPUForHardwarePath(t *testing.T) {
	nvenc := EncodingSettings{
		HardwareAccelerationType:       "nvenc",
		EnableHardwareEncoding:         true,
		HardwareDecodingCodecs:         []string{"vc1"},
		EnableDecodingColorDepth10Hevc: true,
		EnableDecodingColorDepth10Vp9:  true,
		EnableEnhancedNvdecDecoder:     true,
		PreferSystemNativeHwDecoder:    true,
	}
	decodeOnly := EncodingSettings{
		HardwareAccelerationType:       "nvenc",
		EnableHardwareEncoding:         false,
		HardwareDecodingCodecs:         []string{"h264"},
		EnableDecodingColorDepth10Hevc: true,
		EnableDecodingColorDepth10Vp9:  true,
		EnableEnhancedNvdecDecoder:     true,
		PreferSystemNativeHwDecoder:    true,
	}
	copyVideo := Request{InputPath: "/media/movie.mkv", VideoCodec: "copy", AudioCodec: "aac", Container: "ts", Encoding: nvenc}
	audioOnly := Request{InputPath: "/media/movie.mkv", VideoCodec: "none", AudioCodec: "aac", Container: "ts", Encoding: nvenc}
	software := Request{InputPath: "/media/movie.mkv", VideoCodec: "h264", AudioCodec: "aac", Container: "ts",
		VideoSourceCodec: "hevc", Encoding: EncodingSettings{EnableHardwareEncoding: true, HardwareAccelerationType: "none", HardwareDecodingCodecs: []string{"hevc"}}}
	tests := []struct {
		name string
		req  Request
		want Cost
	}{
		{"hardware encode", hardwareEncodeRequest("nvenc", "h264"), Cost{CPU: 1, GPU: 1}},
		{"hardware decode only", hwRequest(decodeOnly, "h264", "", 8), Cost{CPU: 1, GPU: 1}},
		{"software", software, Cost{CPU: 1}},
		{"copied video", copyVideo, Cost{CPU: 1}},
		{"audio only", audioOnly, Cost{CPU: 1}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := EstimateCost(tc.req); got != tc.want {
				t.Fatalf("EstimateCost = %+v, want %+v", got, tc.want)
			}
		})
	}
}
