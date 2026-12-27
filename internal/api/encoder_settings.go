package api

import (
	"context"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/transcode"
)

// throttleSettings is the two members that decide whether a job is throttled
// (issue #78). EnableSegmentDeletion and SegmentKeepSeconds are read here as
// well, only to be ignored on purpose: the reference deletes nothing for the
// playlists this server serves (measured, see docs/13-divergences.md).
func (s *Server) throttleSettings(ctx context.Context) (enabled bool, delaySeconds int) {
	cfg := defaultEncodingConfiguration()
	s.loadSection(ctx, settingEncodingConfig, &cfg)
	return cfg.EnableThrottling, cfg.ThrottleDelaySeconds
}

// subtitleExtractionTimeout is how long an embedded subtitle track may take to
// convert before the request gives up (issue #82). The reference's own ffmpeg
// extraction carries SubtitleExtractionTimeoutMinutes, 30 in its shipped file;
// a value of zero or less is not a request for an immediate failure, so it
// falls back to the shipped default. Measured note: the reference runs this
// extraction during its scan as well as on demand, and
// EnableSubtitleExtraction only gates the scan-time run — the on-demand route
// on this server answers whether the member is on or off, as it does there
// (docs/13-divergences.md, DIV-50).
func (s *Server) subtitleExtractionTimeout(ctx context.Context) time.Duration {
	cfg := defaultEncodingConfiguration()
	s.loadSection(ctx, settingEncodingConfig, &cfg)
	minutes := cfg.SubtitleExtractionTimeoutMinutes
	if minutes <= 0 {
		minutes = defaultEncodingConfiguration().SubtitleExtractionTimeoutMinutes
	}
	return time.Duration(minutes) * time.Minute
}

// encoderSettings is the stored encoding configuration (the Transcoding page,
// GET|POST /System/Configuration/encoding) as the transcoder takes it: the
// members that decide the ffmpeg command line (docs/07, issue #75). A member
// the page never touched keeps the value the reference ships with, so the
// command line of a deployment that never opened the page is the one it always
// had — the hardware members are read by the jobs of issues #83/#84 and are
// deliberately absent here.
func (s *Server) encoderSettings(ctx context.Context) transcode.EncodingSettings {
	cfg := defaultEncodingConfiguration()
	s.loadSection(ctx, settingEncodingConfig, &cfg)
	// -1 is the page's "auto": the reference writes -threads 0 for it, ffmpeg's
	// own default. Writing no flag at all keeps the default command line of
	// this server unchanged.
	threads := cfg.EncodingThreadCount
	if threads < 0 {
		threads = 0
	}
	boost := cfg.DownMixAudioBoost
	hwType := cfg.HardwareAccelerationType
	if canon, ok := canonicalHardwareAccelerationType(hwType); ok {
		hwType = canon
	}
	return transcode.EncodingSettings{
		H264Crf:                            cfg.H264Crf,
		H265Crf:                            cfg.H265Crf,
		Preset:                             cfg.EncoderPreset,
		Threads:                            threads,
		MaxMuxingQueueSize:                 cfg.MaxMuxingQueueSize,
		AudioVBR:                           cfg.EnableAudioVbr,
		DownMixBoost:                       &boost,
		DownMixAlgorithm:                   cfg.DownMixStereoAlgorithm,
		DeinterlaceMethod:                  cfg.DeinterlaceMethod,
		DeinterlaceDoubleRate:              cfg.DeinterlaceDoubleRate,
		HardwareAccelerationType:           hwType,
		HardwareDecodingCodecs:             cfg.HardwareDecodingCodecs,
		EnableDecodingColorDepth10Hevc:     cfg.EnableDecodingColorDepth10Hevc,
		EnableDecodingColorDepth10Vp9:      cfg.EnableDecodingColorDepth10Vp9,
		EnableDecodingColorDepth10HevcRext: cfg.EnableDecodingColorDepth10HevcRext,
		EnableDecodingColorDepth12HevcRext: cfg.EnableDecodingColorDepth12HevcRext,
		EnableEnhancedNvdecDecoder:         cfg.EnableEnhancedNvdecDecoder,
		PreferSystemNativeHwDecoder:        cfg.PreferSystemNativeHwDecoder,
		VaapiDevice:                        cfg.VaapiDevice,
		QsvDevice:                          cfg.QsvDevice,
		EnableHardwareEncoding:             cfg.EnableHardwareEncoding,
		EnableIntelLowPowerH264HwEncoder:   cfg.EnableIntelLowPowerH264HwEncoder,
		EnableIntelLowPowerHevcHwEncoder:   cfg.EnableIntelLowPowerHevcHwEncoder,
		EnableTonemapping:                  cfg.EnableTonemapping,
		EnableVppTonemapping:               cfg.EnableVppTonemapping,
		EnableVideoToolboxTonemapping:      cfg.EnableVideoToolboxTonemapping,
		TonemappingAlgorithm:               cfg.TonemappingAlgorithm,
		TonemappingMode:                    cfg.TonemappingMode,
		TonemappingRange:                   cfg.TonemappingRange,
		TonemappingDesat:                   cfg.TonemappingDesat,
		TonemappingPeak:                    cfg.TonemappingPeak,
		TonemappingParam:                   cfg.TonemappingParam,
		VppTonemappingBrightness:           cfg.VppTonemappingBrightness,
		VppTonemappingContrast:             cfg.VppTonemappingContrast,
	}
}
