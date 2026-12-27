package transcode

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// ticksPerSecond is Jellyfin's tick unit: 100ns per tick, so
// StartTimeTicks/ticksPerSecond gives whole+fractional seconds (docs/04's
// wire format uses the same unit for PositionTicks elsewhere).
const ticksPerSecond = 10_000_000

// buildArgs builds the jellyfin-ffmpeg argument list (everything after the
// binary name) for req. Output paths (-hls_segment_filename, the playlist
// path) are deliberately plain relative filenames, not joined against a job
// directory: Start runs the subprocess with cmd.Dir set to the job
// directory instead, so that the HLS playlist ffmpeg writes references its
// segments by plain relative name ("seg_00000.ts") rather than an absolute
// filesystem path. That matters beyond tidiness — a real HLS client
// resolves a playlist's segment URIs relative to the playlist's own URL, so
// an absolute filesystem path baked into the manifest would resolve to a
// bogus, unservable URL on the client side (internal/api's handleHLSPlaylist/
// handleHLSSegment rely on exactly this relative-naming behavior).
//
// Split out from Start so the argument-construction logic — the part with
// actual branching to get right — is testable without spawning a
// subprocess.
//
// Mode (Remux/Direct Stream/Transcode, docs/07) isn't a parameter: it falls
// out of req.VideoCodec/req.AudioCodec being "copy" or not, which is also
// exactly what determines which encode flags are valid to add (stream-copy
// flags like -b:v have no meaning applied to a copied stream).
func buildArgs(req Request) []string {
	args := encodeArgs(req)
	_, hardwareEncode := hardwareEncodeSelection(req)
	if v := req.VideoCodec; v != "" && v != "copy" && v != "none" {
		// cut on the segment grid, so the media playlist can be laid out
		// before the first segment exists
		seg := req.SegmentSeconds
		if seg <= 0 {
			seg = defaultSegmentSeconds
		}
		if !hardwareEncode {
			args = append(args, "-force_key_frames", fmt.Sprintf("expr:gte(t,n_forced*%d)", seg))
			if v == "h264" || v == "hevc" {
				// no extra key frames on a scene change: the segment grid is the plan
				args = append(args, "-sc_threshold", "0")
			}
		}
	}
	return append(args, hlsOutputArgs(req)...)
}

// ProgressiveArgs builds the ffmpeg arguments of a transcode written to
// stdout as one stream in format (mp4, matroska, mpegts, ...): the same
// mapping and codecs as an HLS job, then the muxer.
func ProgressiveArgs(req Request, format string) []string {
	args := append([]string{"-v", "error", "-nostdin"}, encodeArgs(req)...)
	if n := req.Encoding.MaxMuxingQueueSize; n > 0 {
		args = append(args, "-max_muxing_queue_size", strconv.Itoa(n))
	}
	if format == "mp4" {
		// a non-seekable output: fragments instead of a trailing index
		args = append(args, "-movflags", "frag_keyframe+empty_moov+default_base_moof")
	}
	return append(args, "-f", format, "pipe:1")
}

// encodeArgs is the input, stream mapping and codec part shared by the HLS
// and the progressive output.
func encodeArgs(req Request) []string {
	var args []string

	// -ss before -i is fast (input-side) seek: ffmpeg seeks by demuxing
	// straight to the target timestamp instead of decoding and discarding
	// every frame before it, which matters for an HLS job where the
	// client is waiting on the first segment.
	if req.StartTimeTicks > 0 {
		// rounded up to the millisecond: a seek to the time of a key frame must
		// not land a hair before it, on the key frame before
		ms := (req.StartTimeTicks + ticksPerSecond/1000 - 1) / (ticksPerSecond / 1000)
		args = append(args, "-ss", strconv.FormatFloat(float64(ms)/1000, 'f', 3, 64))
	}

	// hardware decoding and the device initialisation a hardware encoder
	// needs: input-side flags of the accelerator the operator selected
	// (issues #83/#84); "none" and unsupported codecs write nothing.
	args = append(args, hardwareInputArgs(req)...)

	burn := req.Subtitle != nil && !(req.VideoCodec == "" || req.VideoCodec == "copy")
	args = append(args, canvasArgs(req.Subtitle)...)
	args = append(args, "-i", req.InputPath)
	subInput := 0
	if burn && req.Subtitle.Bitmap && req.Subtitle.External {
		// the pictures of a sidecar are a second input, seeked like the first
		if req.StartTimeTicks > 0 {
			ms := (req.StartTimeTicks + ticksPerSecond/1000 - 1) / (ticksPerSecond / 1000)
			args = append(args, "-ss", strconv.FormatFloat(float64(ms)/1000, 'f', 3, 64))
		}
		args = append(args, canvasArgs(req.Subtitle)...)
		args = append(args, "-i", req.Subtitle.Path)
		subInput = 1
	}

	// no tags, language names or chapters in the output: the transport stream's
	// stream table carries no language descriptor
	args = append(args, "-map_metadata", "-1", "-map_chapters", "-1")
	if n := req.Encoding.Threads; n > 0 {
		// the reference writes -threads for the automatic case too (-1 -> 0,
		// which is ffmpeg's own default); writing none keeps a deployment that
		// never touched the page on the command line it has always had
		args = append(args, "-threads", strconv.Itoa(n))
	}
	// Burn-in (docs/contract/specs/subtitles.md, "Burned-in subtitles") is a
	// filter on the video, so it needs a re-encode: a copied video stream
	// cannot be filtered (the caller promotes the mode, see
	// internal/playback.Options.BurnSubtitle).
	videoMap := "0:v:0"
	if burn && req.Subtitle.Bitmap {
		// Bitmap tracks (PGS, DVD, DVB) are decoded to pictures, scaled to
		// the output picture and overlaid on it.
		args = append(args, "-filter_complex", bitmapGraph(req, subInput))
		videoMap = "[v]"
	}
	audioOnly := req.VideoCodec == "none"
	if audioOnly {
		// an audio file: nothing to map or encode on the picture side
		args = append(args, "-vn")
	} else {
		args = append(args, "-map", videoMap)
	}
	if req.AudioStreamIndex != nil {
		args = append(args, "-map", fmt.Sprintf("0:%d", *req.AudioStreamIndex))
	} else {
		args = append(args, "-map", "0:a:0")
	}

	videoCopy := req.VideoCodec == "" || req.VideoCodec == "copy" || req.VideoCodec == "none"
	audioCopy := req.AudioCodec == "" || req.AudioCodec == "copy"

	if audioOnly {
		// no picture
	} else if videoCopy {
		args = append(args, "-c:v", "copy")
	} else {
		args = append(args, videoEncodeArgs(req)...)
		if vf := videoFilter(req, burn); vf != "" {
			args = append(args, "-vf", vf)
		}
	}

	if audioCopy {
		args = append(args, "-c:a", "copy")
		if req.StartTimeTicks > 0 && !videoCopy {
			// after a seek the copied sound would start at the key frame before
			// the position, ahead of the re-encoded picture
			args = append(args, "-copypriorss:a", "0")
		}
		if req.AudioDropTicks > 0 && !videoCopy {
			// the picture of a seek close to the end of the file begins before
			// the position asked for (at the start of a file shorter than the
			// margin, with no seek of its own), the sound does not
			args = append(args, "-bsf:a", fmt.Sprintf("noise=drop='lt(pts*tb\\,%s)'", strconv.FormatFloat(float64(req.AudioDropTicks)/ticksPerSecond, 'f', 3, 64)))
		}
	} else {
		enc := req.AudioEncoder
		if enc == "" {
			enc = req.AudioCodec
		}
		args = append(args, "-c:a", enc)
		if enc == "libopus" {
			args = append(args, "-strict", "-2")
		}
		// Without a channel plan from the caller the sound is downmixed to
		// stereo: the common case for a client that needed audio transcoded in
		// the first place is a browser/mobile decoder without multichannel
		// support.
		ch := req.AudioChannels
		if ch <= 0 {
			ch = 2
		}
		// A fold-down to stereo can name the matrix that mixes it
		// (DownMixStereoAlgorithm): the pan filter then replaces -ac, because
		// it writes the two channels itself.
		matrix := ""
		if req.AudioBoost {
			matrix = downMixMatrix(req.Encoding.DownMixAlgorithm)
		}
		if matrix == "" {
			args = append(args, "-ac", strconv.Itoa(ch))
		}
		// A quality mode is a property of the encoder, not of the codec: the
		// reference asks libfdk_aac for a VBR level and libmp3lame for average
		// bit rate at the same target rate, and leaves the encoders without one
		// on the bit rate. A client that refuses the quality mode
		// (EnableAudioVbrEncoding=false) gets the bit rate whatever the server
		// asks for.
		if req.Encoding.AudioVBR && !req.NoAudioVBR {
			switch enc {
			case "libfdk_aac":
				args = append(args, "-vbr:a", strconv.Itoa(aacVBRLevel(req.AudioBitrate, ch)))
			case "libmp3lame":
				args = append(args, "-abr:a", "1")
				if req.AudioBitrate > 0 {
					args = append(args, "-b:a", strconv.Itoa(req.AudioBitrate))
				}
			default:
				if req.AudioBitrate > 0 {
					args = append(args, "-ab", strconv.Itoa(req.AudioBitrate))
				}
			}
		} else if req.AudioBitrate > 0 {
			args = append(args, "-ab", strconv.Itoa(req.AudioBitrate))
		}
		var filters []string
		if matrix != "" {
			filters = append(filters, matrix)
		}
		if req.AudioBoost {
			// a surround mix folded down to stereo comes out quieter
			filters = append(filters, "volume="+strconv.FormatFloat(downMixBoost(req.Encoding.DownMixBoost), 'f', -1, 64))
		}
		if len(filters) > 0 {
			args = append(args, "-af", strings.Join(filters, ","))
		}
	}

	return args
}

const (
	// defaultH264Crf and defaultH265Crf are the constant qualities of a
	// re-encode the reference ships with (H264Crf/H265Crf).
	defaultH264Crf = 23
	defaultH265Crf = 28
	// defaultEncoderPreset is what EncoderPreset's "auto" resolves to.
	defaultEncoderPreset = "veryfast"
	// defaultDownMixBoost is DownMixAudioBoost's default: the gain that puts
	// the level a fold-down loses back.
	defaultDownMixBoost = 2
)

// aacVBRLevel is the quality libfdk_aac is asked for when the server has
// EnableAudioVbr on and the request does not refuse it: the level follows the
// bit rate asked for, per channel (measured on the reference: 192000 for six
// channels is -vbr:a 2, 256000 -vbr:a 2, 288000 -vbr:a 3, 384000 -vbr:a 4,
// 576000 -vbr:a 5, and a two-channel 64000 is -vbr:a 2). No bit rate is the
// top level: the reference writes -vbr:a 5 there.
func aacVBRLevel(bitrate, channels int) int {
	if bitrate <= 0 || channels <= 0 {
		return 5
	}
	perChannel := bitrate / channels
	switch {
	case perChannel < 32000:
		return 1
	case perChannel < 48000:
		return 2
	case perChannel < 64000:
		return 3
	case perChannel < 96000:
		return 4
	default:
		return 5
	}
}

// crf is the constant quality of an encode: the configured value, or the
// shipped default when the settings say nothing (0).
func crf(configured, fallback int) int {
	if configured > 0 {
		return configured
	}
	return fallback
}

// encoderPreset is EncoderPreset as the encoder takes it: "auto" (and an
// empty value) keeps the cheap preset this server has always written.
func encoderPreset(req Request) string {
	p := strings.TrimSpace(req.Encoding.Preset)
	if p == "" || strings.EqualFold(p, "auto") {
		return defaultEncoderPreset
	}
	return p
}

// downMixBoost is the gain applied to a folded-down mix: the configured value,
// or the shipped default when the settings say nothing (nil).
func downMixBoost(configured *float64) float64 {
	if configured == nil {
		return defaultDownMixBoost
	}
	return *configured
}

// downMixMatrix is the pan filter of a named DownMixStereoAlgorithm, the way
// the reference writes it for a 5.1 source: the coefficient of every source
// channel in each of the two output ones. "None" (and the Ac4 algorithm,
// which has no 5.1 matrix) leave the plain stereo downmix.
func downMixMatrix(algorithm string) string {
	switch algorithm {
	case "Dave750":
		return "pan=stereo|c0=0.5*c2+0.707*c0+0.707*c4+0.5*c3|c1=0.5*c2+0.707*c1+0.707*c5+0.5*c3"
	case "NightmodeDialogue":
		return "pan=stereo|c0=c2+0.30*c0+0.30*c4|c1=c2+0.30*c1+0.30*c5"
	case "Rfc7845":
		return "pan=stereo|c0=0.374107*c2+0.529067*c0+0.458186*c4+0.264534*c5+0.374107*c3|c1=0.374107*c2+0.529067*c1+0.458186*c5+0.264534*c4+0.374107*c3"
	}
	return ""
}

// hlsTimestampOffset is the shift (seconds) the segments' timestamps carry
// against the source's: the reference writes every HLS segment 10 s later than
// the picture's own time, whatever the position the transcode starts at.
const hlsTimestampOffset = 10

// hlsMuxDelay is the MPEG-TS muxer delay that produces that shift. The muxer
// adds twice its delay to every timestamp (and starts its clock reference
// that delay before the first one), after the format layer has moved
// timestamps that would be negative up to zero. That order is what the
// reference's segments show: the source's own start (a few milliseconds
// of audio priming or picture reordering ahead of the first frame, which
// MP4 and Matroska files hold as negative times) is lifted to zero first
// and the 10 s come on top, so the first sound of a file is at exactly 10 s,
// where an output offset of 10 s would leave the priming at 9.98 s.
const hlsMuxDelay = hlsTimestampOffset / 2

// segmentTimeMargin is how far before a key frame's time a cut is placed, so
// the frame itself opens the new segment whatever the rounding of its time.
const segmentTimeMargin = 0.005

// IsFMP4 reports whether container names fragmented MP4, the segment format
// an HLS client that asks for "mp4" gets (playback.hls.R22). The reference
// compares the name case-insensitively and treats every other name as a plain
// file extension: "fmp4" or "webm" write MPEG-TS segments under that
// extension, only "mp4" switches the muxer.
func IsFMP4(container string) bool { return strings.EqualFold(container, "mp4") }

// InitFileName is the name of the initialization segment an fMP4 HLS job
// writes next to its media segments. It carries the picture's codec
// configuration and the track's timescale, so a player needs it before the
// first media segment; the media playlist names it under the number -1.
func InitFileName(container string) string { return "seg_init." + container }

// hlsOutputArgs is the HLS muxer part of an HLS job. A job always numbers its
// segments from req.StartNumber and shifts the timestamps by the seek offset
// (the muxer delay adds hlsTimestampOffset), so the segment n of a job that
// starts at the position of segment n looks like the one a transcode from the
// start of the file writes. A copied picture is cut at req.Cuts (the key frame plan) with
// the segment muxer; everything else is cut by the HLS muxer on its grid.
// Fragmented MP4 (a request that names "/"mp4"/" as the container) always goes
// through the HLS muxer: the segment muxer writes no initialization segment,
// and a player of fMP4 needs one (playback.hls.R22).
func hlsOutputArgs(req Request) []string {
	var args []string
	segmentSeconds := req.SegmentSeconds
	if segmentSeconds <= 0 {
		segmentSeconds = defaultSegmentSeconds
	}
	container := req.Container
	if container == "" {
		// Container is documented as always set by the caller; this is a
		// defensive fallback only, so a Request built by hand (e.g. in a
		// test) doesn't produce an extension-less segment filename.
		container = "ts"
	}
	seek := float64(req.StartTimeTicks) / ticksPerSecond
	fmp4 := IsFMP4(container)
	args = append(args,
		"-muxdelay", strconv.Itoa(hlsMuxDelay), "-muxpreload", "0",
		"-output_ts_offset", strconv.FormatFloat(seek, 'f', 3, 64),
	)

	if req.Cuts != nil && req.VideoCodec == "copy" && !fmp4 {
		var times []string
		for _, c := range req.Cuts {
			if c > req.StartTimeTicks+ticksPerSecond/1000 {
				times = append(times, strconv.FormatFloat(float64(c)/ticksPerSecond-segmentTimeMargin, 'f', 3, 64))
			}
		}
		if len(times) == 0 {
			times = []string{"1000000"} // one segment to the end
		}
		return append(args,
			"-f", "segment",
			"-segment_times", strings.Join(times, ","),
			"-segment_format", "mpegts",
			"-segment_start_number", strconv.Itoa(req.StartNumber),
			"-reset_timestamps", "0",
			"-segment_list", "main.m3u8",
			"-segment_list_type", "m3u8",
			"seg_%05d."+container,
		)
	}

	if n := req.Encoding.MaxMuxingQueueSize; n > 0 {
		args = append(args, "-max_muxing_queue_size", strconv.Itoa(n))
	}
	args = append(args,
		"-f", "hls",
		"-hls_time", strconv.Itoa(segmentSeconds),
		// "event", not "vod": confirmed directly against a real movie file
		// (not just a short synthetic clip) that ffmpeg's hls muxer holds
		// "vod"'s playlist entirely in memory and writes main.m3u8 to disk
		// only once, at the very end of the whole encode. "event" writes the
		// playlist progressively after every segment (still keeping every
		// segment, unlike the default "live" type's sliding window) and
		// appends #EXT-X-ENDLIST once the source is fully consumed.
		"-hls_playlist_type", "event",
	)
	if fmp4 {
		// The reference's fMP4 output, flag for flag: the moov of every
		// segment is a discontinuity fragment (the init segment carries the
		// real one) and the sidx box is left out, so a segment is playable
		// with the init segment alone.
		args = append(args,
			"-hls_segment_type", "fmp4",
			"-hls_fmp4_init_filename", InitFileName(container),
			"-hls_flags", "independent_segments",
			"-start_number", strconv.Itoa(req.StartNumber),
			"-hls_segment_filename", "seg_%05d."+container,
			"-hls_segment_options", "movflags=+frag_discont+skip_sidx",
			"main.m3u8",
		)
		return args
	}
	args = append(args,
		"-hls_segment_type", "mpegts",
		"-hls_flags", "independent_segments",
		"-start_number", strconv.Itoa(req.StartNumber),
		"-hls_segment_filename", "seg_%05d."+container,
		"main.m3u8",
	)

	return args
}

// videoFilter builds the -vf chain of a re-encode: the text-subtitle burn-in
// first, at the source resolution (libass lays the text out for the picture
// it is given, so rendering before the scale keeps the proportions of the
// authored style), then the scale. A bitmap burn-in is a filter graph of its
// own (see buildArgs) and contributes nothing here. After an input-side seek
// the frames restart at zero while the cues keep their absolute times, so the
// chain shifts the timestamps by the seek offset around the renderer.
func videoFilter(req Request, burn bool) string {
	if burn && !req.Subtitle.Bitmap {
		// colour tags, scaling and pixel format first: the renderer lays the
		// text out on the picture the viewer gets
		chain := []string{burnVideoFilter(req)}
		seek := req.StartTimeTicks > 0
		if seek {
			chain = append(chain, fmt.Sprintf("setpts=PTS+%s/TB", strconv.FormatFloat(float64(req.StartTimeTicks)/ticksPerSecond, 'f', 3, 64)))
		}
		f := "subtitles=f=" + quoteFilterValue(req.Subtitle.Path)
		if req.Subtitle.Embedded {
			f += fmt.Sprintf(":si=%d", req.Subtitle.Index)
		}
		if req.Subtitle.Charset != "" {
			f += ":charenc=" + req.Subtitle.Charset
		}
		if req.FontsDir != "" {
			f += ":fontsdir=" + quoteFilterValue(req.FontsDir)
		}
		chain = append(chain, f)
		if seek {
			chain = append(chain, "setpts=PTS-STARTPTS")
		}
		if hw := hardwareVideoFormat(req); hw != "format=yuv420p" {
			chain = append(chain, hw)
		}
		return strings.Join(chain, ",")
	}
	if burn && req.Subtitle.Bitmap {
		return ""
	}
	plan, toneMap := toneMappingSelection(req)
	primaries, transfer, space := "bt709", "bt709", "bt709"
	if toneMap {
		primaries, transfer, space = toneMapSourceColors(req)
	}
	chain := []string{setParamsFilter(primaries, transfer, space)}
	if d := deinterlaceFilter(req); d != "" {
		chain = append(chain, d)
	}
	if toneMap && plan.kind == toneMapVPP {
		if sc := vppScaleFilter(req); sc != "" {
			chain = append(chain, sc)
		}
	} else if sc := scaleFilter(req); sc != "" {
		chain = append(chain, sc)
	}
	if toneMap {
		chain = append(chain, toneMapFilter(req, plan))
	} else {
		chain = append(chain, hardwareVideoFormat(req))
	}
	return strings.Join(chain, ",")
}

// deinterlaceFilter is the filter that deinterlaces an interlaced source
// before it is scaled and encoded, written the way the reference writes it:
// the method (yadif by default, bwdif on request) with all the defaults and
// the doubled-rate flag as its first argument (yadif=0:-1:0 / yadif=1:-1:0).
// A progressive source is left alone — the reference only deinterlaces what
// its media info reports as interlaced.
func deinterlaceFilter(req Request) string {
	if !req.Interlaced {
		return ""
	}
	method := req.Encoding.DeinterlaceMethod
	if method == "" {
		method = "yadif"
	}
	rate := 0
	if req.Encoding.DeinterlaceDoubleRate {
		rate = 1
	}
	return fmt.Sprintf("%s=%d:-1:0", method, rate)
}

// scaleFilter is the scale of a re-encoded picture, written the way the
// reference writes it: the width and height are limits on the picture's
// display size (the pixel size times the sample aspect ratio, "a"), rounded
// down to even numbers, and the other side follows from the aspect. A limit
// on the width alone, on the height alone, and on both have each their own
// form; a request with no limit at all is held to the size of the source.
func scaleFilter(req Request) string {
	w, h := req.MaxWidth, req.MaxHeight
	if w <= 0 && h <= 0 {
		w, h = req.SourceWidth, req.SourceHeight
	}
	widthAlign := 2
	if plan, ok := hardwareEncodeSelection(req); ok && plan.accelerator == "v4l2m2m" {
		// the v4l2m2m H.264 encoder requires a width divisible by 64
		widthAlign = 64
	}
	switch {
	case w > 0 && h > 0:
		return fmt.Sprintf(`scale=trunc(min(max(iw\,ih*a)\,min(%d\,%d*a))/%d)*%d:trunc(min(max(iw/a\,ih)\,min(%d/a\,%d))/2)*2`, w, h, widthAlign, widthAlign, w, h)
	case w > 0:
		return fmt.Sprintf(`scale=trunc(min(max(iw\,ih*a)\,%d)/%d)*%d:trunc(ow/a/2)*2`, w, widthAlign, widthAlign)
	case h > 0:
		if widthAlign == 2 {
			return fmt.Sprintf(`scale=trunc(oh*a/2)*2:min(max(iw/a\,ih)\,%d)`, h)
		}
		return fmt.Sprintf(`scale=trunc(oh*a/%d)*%d:min(max(iw/a\,ih)\,%d)`, widthAlign, widthAlign, h)
	}
	return ""
}

// bufSize is the rate control buffer of an encode held to maxrate: twice the
// rate, kept within the 32-bit option range of ffmpeg (a client that states no
// real limit sends a ceiling near 2^31 and twice that overflows it).
func bufSize(maxrate int) int {
	if maxrate > math.MaxInt32/2 {
		return math.MaxInt32
	}
	return 2 * maxrate
}

// videoEncodeArgs is the encoder part of a re-encoded picture. H.264 and HEVC
// are written with the reference's encoder settings: constant quality capped
// by the requested bit rate, the "veryfast" preset with a light motion search,
// closed GOPs, and the profile and level only when the request names them. The
// B-frames of those presets are what puts the decode time of the first picture
// of a segment ahead of its presentation time.
func videoEncodeArgs(req Request) []string {
	if plan, ok := hardwareEncodeSelection(req); ok {
		return hardwareVideoEncodeArgs(req, plan)
	}
	maxrate := CapVideoBitrate(req.VideoBitrate, req.VideoSourceBitrate, req.VideoSourceCodec, req.VideoCodec, req.VideoSourceBitDepth)
	rate := []string{"-maxrate", strconv.Itoa(maxrate), "-bufsize", strconv.Itoa(bufSize(maxrate))}
	switch req.VideoCodec {
	case "av1":
		return av1SoftwareEncodeArgs(req, maxrate)
	case "h264":
		args := []string{"-c:v", "libx264", "-preset", encoderPreset(req), "-crf", strconv.Itoa(crf(req.Encoding.H264Crf, defaultH264Crf))}
		args = append(args, rate...)
		if req.H264Profile != "" {
			args = append(args, "-profile:v", req.H264Profile)
		}
		if req.H264Level != "" {
			args = append(args, "-level", req.H264Level)
		}
		return append(args, "-x264opts", "subme=0:me_range=16:rc_lookahead=10:me=hex:open_gop=0")
	case "hevc":
		args := []string{"-c:v", "libx265", "-tag:v", "hvc1", "-preset", encoderPreset(req), "-crf", strconv.Itoa(crf(req.Encoding.H265Crf, defaultH265Crf))}
		args = append(args, rate...)
		if req.H264Profile != "" {
			args = append(args, "-profile:v", req.H264Profile)
		}
		return append(args, "-x265-params", "no-scenecut=1:no-open-gop=1:no-info=1:subme=3:merange=25:rc-lookahead=10:me=star:ctu=32:max-tu-size=32:min-cu-size=16:rskip=2:rskip-edge-threshold=2:no-sao=1:no-strong-intra-smoothing=1")
	}
	args := []string{"-c:v", req.VideoCodec}
	if req.VideoBitrate > 0 {
		b := strconv.Itoa(req.VideoBitrate)
		args = append(args, "-b:v", b, "-maxrate", b, "-bufsize", strconv.Itoa(bufSize(req.VideoBitrate)))
	}
	return args
}

// av1SoftwareEncodeArgs is the software AV1 encoder the reference falls back
// to when the selected accelerator has no AV1 hardware encoder. The flags are
// measured on jellyfin 12.2: libsvtav1 with preset 10, a target bit rate
// without maxrate, the svt-av1 parameter string and the segment GOP.
func av1SoftwareEncodeArgs(req Request, rate int) []string {
	seg := req.SegmentSeconds
	if seg <= 0 {
		seg = defaultSegmentSeconds
	}
	args := []string{"-c:v", "libsvtav1", "-preset", "10", "-b:v", strconv.Itoa(rate), "-bufsize", strconv.Itoa(rate * 2), "-svtav1-params", "rc=1:tune=0:film-grain=0:enable-overlays=1:enable-tf=0"}
	if frames := hardwareSegmentFrames(req); frames > 0 {
		args = append(args, "-g", strconv.Itoa(frames), "-keyint_min", strconv.Itoa(frames))
	} else {
		args = append(args, "-force_key_frames", fmt.Sprintf("expr:gte(t,n_forced*%d)", seg))
	}
	return args
}

// quoteFilterValue escapes v for use as a filter option value inside a
// -vf chain. ffmpeg parses the argument twice (ffmpeg-filters(1), "Notes on
// filtergraph escaping"): first the option separators of the filter, then the
// graph's own, so a value is escaped for the option level (\ ' :) and the
// result again for the graph level (\ ' [ ] , ;).
func quoteFilterValue(v string) string {
	esc := func(s, special string) string {
		var b strings.Builder
		for _, r := range s {
			if r == '\\' || strings.ContainsRune(special, r) {
				b.WriteByte('\\')
			}
			b.WriteRune(r)
		}
		return b.String()
	}
	return esc(esc(v, `':`), `'[],;`)
}

// CapVideoBitrate is the rate the reference holds an encoded picture to: the
// requested rate, lowered to what the source's own picture is judged to need.
// A source at up to 2 Mb/s counts 2.5 times, up to 3 Mb/s twice, anything
// above once; that figure is then scaled by 4 up to 500 kb/s, 3 up to 1 Mb/s,
// 2.5 up to 2 Mb/s and 2 up to 3 Mb/s (at least the ratio of the two codecs'
// efficiency, hevc and av1 counting 0.6), and never exceeds the request.
// A source deeper than 8 bits is judged to need more: the figure is raised by
// BitDepthFactor of the source rate before the request and the codec ladder
// apply. Without a request (0) or a known source rate the request stands.
func CapVideoBitrate(requested, source int, sourceCodec, outCodec string, bitDepth int) int {
	if requested <= 0 || source <= 0 {
		return requested
	}
	// (each step rounds to a whole number, halves to even)
	x := float64(source)
	switch {
	case source <= 2000000:
		x = math.RoundToEven(x * 2.5)
	case source <= 3000000:
		x = math.RoundToEven(x * 2)
	}
	if bitDepth > 8 {
		x = math.RoundToEven(x * BitDepthFactor(source))
	}
	x = min(x, float64(requested))
	// (a target more efficient than the source never lowers the figure)
	f := max(1, codecEfficiency(outCodec)/codecEfficiency(sourceCodec))
	switch {
	case x <= 500000:
		f = max(f, 4)
	case x <= 1000000:
		f = max(f, 3)
	case x <= 2000000:
		f = max(f, 2.5)
	case x <= 3000000:
		f = max(f, 2)
	}
	return min(int(math.RoundToEven(f*x)), requested)
}

// BitDepthFactor is how much more the reference allows a picture deeper than
// 8 bits, by the source rate (bits/s): 1.5 up to 4 Mb/s, 1.2 up to 8 Mb/s,
// 1.1 up to 12 Mb/s, 1.05 above (measured on 10-bit H.264 and HEVC sources
// from 40 kb/s to 34 Mb/s).
func BitDepthFactor(source int) float64 {
	switch {
	case source <= 4000000:
		return 1.5
	case source <= 8000000:
		return 1.2
	case source <= 12000000:
		return 1.1
	}
	return 1.05
}

func codecEfficiency(codec string) float64 {
	switch strings.ToLower(codec) {
	case "hevc", "h265", "av1":
		return 0.6
	}
	return 1
}
