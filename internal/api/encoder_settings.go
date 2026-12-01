package api

import (
	"context"

	"github.com/rafaelvieiras/tinyfin/internal/transcode"
)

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
	return transcode.EncodingSettings{
		H264Crf:               cfg.H264Crf,
		H265Crf:               cfg.H265Crf,
		Preset:                cfg.EncoderPreset,
		Threads:               threads,
		MaxMuxingQueueSize:    cfg.MaxMuxingQueueSize,
		AudioVBR:              cfg.EnableAudioVbr,
		DownMixBoost:          &boost,
		DownMixAlgorithm:      cfg.DownMixStereoAlgorithm,
		DeinterlaceMethod:     cfg.DeinterlaceMethod,
		DeinterlaceDoubleRate: cfg.DeinterlaceDoubleRate,
	}
}
