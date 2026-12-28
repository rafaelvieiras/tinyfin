# 07 — Transcoding pipeline

## Division of responsibility

`jellyfin-ffmpeg` does 100% of the encoding/decoding work, as an external subprocess. Tinyfin's
own code is the layer above it: deciding *whether* to invoke it, *how*, and managing the
lifecycle of the resulting output. This split is not an implementation detail — it's the whole
reason forking or reimplementing FFmpeg was correctly ruled out (decision **D2**,
`00-decision-log.md`): the hard, expensive-to-get-right part (codec correctness, hardware
acceleration interop, HDR tone mapping) is exactly what `jellyfin-ffmpeg` already solved and
actively maintains. Reimplementing it would be pure duplicated effort with no compatibility
upside.

## Playback modes, cheapest to most expensive

1. **Direct Play** — file served as-is. No server-side processing.
2. **Remux** — container changed, both streams copied untouched.
3. **Direct Stream** — video copied untouched; only audio is transcoded (e.g. the client can't
   decode the source audio codec).
4. **Transcode** — video (and typically audio) re-encoded, generally packaged as HLS.

## The decision

A client submits a device profile — codecs, containers, resolutions, and bitrates it can play
natively — as part of a `PlaybackInfo`-equivalent request (see `04` for the API-surface side of
this). The server compares that profile against the actual source file and selects the cheapest
mode from the list above that satisfies both. This is a rules engine over a known, enumerable set
of properties (container, video codec, audio codec, resolution, bitrate, HDR format) — not
something requiring machine learning or heuristics, but something requiring the rules to be
*correct*, because an incorrect decision either wastes server resources (unnecessary transcode) or
produces a stream the client can't actually play (incorrect Direct Play).

## Device profiles

A device profile describes what one real client is known to support — codecs, containers,
resolutions, bitrates. This is a distinct concept from `DeviceStore` (`05`): that store holds
durable *device records* (the `DeviceId`/token pairing a client authenticates with, `04`); a
device profile is about playback *capability*, keyed by client identity, not by one paired
device instance. Neither needs the other to exist.

Per the negotiation contract (`04`), a client normally submits its own device profile inline as
part of the `PlaybackInfo`-equivalent request — that inline profile is authoritative whenever
it's present, since it reflects exactly what that client build actually supports. Tinyfin's own
profile set exists only as a fallback for the client builds that don't send one, so it needs to
be looked up by *client identity*, not by request content: the `Client=` field already parsed out
of the `Authorization` header (`04`) is the natural key, since it's present on every authenticated
request regardless of whether a profile was submitted.

**Format (O2, resolved):** compiled into the binary as a Go value — `map[string]DeviceProfile`
keyed on that `Client` string — not a row in `05`'s storage interface. A profile is static
configuration data describing a piece of client software, not user data; it doesn't need to
survive a restart differently than the binary itself does, doesn't need runtime CRUD for v1, and
keeping it out of the storage interface avoids adding a migration path for something that changes
on a release cadence, not a per-deployment one. The `DeviceProfile` shape itself is the same
struct either way — built-in fallback entries and client-submitted profiles both decode into the
one Go type matching the wire-level `DeviceProfile` object (`04`), so there's no separate internal
format to keep in sync with the wire one. A `Client` string with no matching entry — and no inline
profile on the request — falls through to a single built-in conservative default profile (Direct
Play limited to a narrow baseline container/codec set, everything else forced through Transcode)
rather than failing the request outright.

**Initial coverage (O2, resolved):** the reference deployment's own clients — Jellyfin Web and the
official Jellyfin Android/iOS apps — get a built-in profile at launch. The reference
implementation ships dozens of these covering every client its maintainers have ever encountered,
which is ongoing maintenance burden with a long tail of low-value entries; Tinyfin instead starts
with only the clients actually in use and grows the set on demand as new clients get pointed at a
real deployment, relying on the conservative-default fallback above to keep an unrecognized client
working (just not optimally) in the meantime.

## Execution

The API/metadata role's playback-decision logic hands off to the transcode worker role (`03`)
with: source file reference, target mode, and the specific parameters that mode requires (target
container/codec/bitrate for Transcode; target audio codec alone for Direct Stream). The transcode
worker builds the actual `jellyfin-ffmpeg` command line — stream mapping, filters, hardware
acceleration flags for the vendor available on that worker (NVENC/VAAPI/QSV/AMF/V4L2, mirroring
the accelerators `jellyfin-ffmpeg` itself supports) — and manages the subprocess: starting it,
streaming output as HLS segments, and tearing it down when the client disconnects or finishes.

**The segment container.** The client's `SegmentContainer` names the segment file extension, and the value
`mp4` (any letter case) selects fragmented MP4: the HLS muxer gets `-hls_segment_type fmp4` and an
initialization segment (`-hls_fmp4_init_filename`), the segments carry `-hls_segment_options
movflags=+frag_discont+skip_sidx`, and the media playlist is version 7 with an `#EXT-X-MAP` line naming entry
`-1` (`playback.hls.R22`). MPEG-TS stays the default and every other value is only an extension change, as it
is on the reference. An fMP4 job always uses the HLS muxer, including for a copied picture, because the
segment muxer the TS path uses for a copied Matroska picture writes no initialization segment.

**The encoding settings.** The Transcoding page (`GET|POST /System/Configuration/encoding`)
decides the encoder part of the command line, member by member, each flag measured on the
reference (issue #75):

| Member | Default | Flag |
|---|---|---|
| `H264Crf` / `H265Crf` | 23 / 28 | `-crf N` on the H.264 / HEVC encoder |
| `EncoderPreset` | `auto` | `-preset N`; `auto` keeps `veryfast` |
| `EncodingThreadCount` | -1 | `-threads N` when positive; -1/0 writes nothing (ffmpeg decides, which is what the reference's `-threads 0` amounts to) |
| `MaxMuxingQueueSize` | 2048 | `-max_muxing_queue_size N` |
| `EnableAudioVbr` | false | a quality mode in place of the plain rate, per encoder: `-vbr:a 5` for `libfdk_aac`, `-abr:a 1` with the rate kept for `libmp3lame`, the bit rate alone for encoders without one |
| `DownMixAudioBoost` | 2 | `volume=N`, applied when a mix is folded down to stereo |
| `DownMixStereoAlgorithm` | `None` | `Dave750` / `NightmodeDialogue` / `Rfc7845` write their `pan=stereo|…` matrix instead of `-ac 2` |
| `DeinterlaceMethod` / `DeinterlaceDoubleRate` | `yadif` / false | `yadif=0:-1:0` (or `bwdif=1:-1:0`) in the filter chain of a re-encoded **interlaced** source, before the scale |

The command line of a deployment that never opened the page is the one it always had, with one
exception worth its own sentence: `-max_muxing_queue_size 2048` is now always written, where this
server used to leave ffmpeg's own default of 128 packets — the queue size that makes a high-bitrate
source fail with "Too many packets buffered for output stream".

**Hardware decoding (issue #83).** The input-side decoder of a re-encoded picture follows the
Transcoding page's operator selection. `HardwareAccelerationType=none` (or an empty value) writes no
new flag at all: the command line is the one this server always wrote. With any other value the
source picture must be listed in `HardwareDecodingCodecs` (default `["h264","vc1"]`), supported by
the accelerator in the codec matrix the web client ships, and pass the depth/profile gates:

| Source picture | Hardware decoding allowed on |
|---|---|
| h264 | amf, nvenc, qsv, vaapi, rkmpp, videotoolbox, v4l2m2m |
| hevc (8-bit) | amf, nvenc, qsv, vaapi, rkmpp, videotoolbox |
| mpeg1video | rkmpp |
| mpeg2video | amf, nvenc, qsv, vaapi, rkmpp |
| mpeg4 | nvenc, rkmpp |
| vc1 | amf, nvenc, qsv, vaapi |
| vp8 | nvenc, qsv, vaapi, rkmpp, videotoolbox |
| vp9, av1 | amf, nvenc, qsv, vaapi, rkmpp, videotoolbox |

10-bit HEVC is limited to amf, nvenc, qsv, vaapi and rkmpp and needs
`EnableDecodingColorDepth10Hevc`; 10-bit VP9 is limited to the same list and needs
`EnableDecodingColorDepth10Vp9`. HEVC range extension (profile `Rext`, or a Main 4:2:2/4:4:4
profile) is limited to nvenc, qsv and vaapi, and needs `EnableDecodingColorDepth10HevcRext` for
8/10-bit sources or `EnableDecodingColorDepth12HevcRext` for 12-bit sources. `EnableEnhancedNvdecDecoder`
selects the enhanced NVDEC path (`-hwaccel cuda ... -hwaccel_flags +unsafe_output -threads 1`) on nvenc
and false selects the explicit `<codec>_cuvid` decoder; `PreferSystemNativeHwDecoder` makes qsv use the
OS-native VA-API decoder (`-init_hw_device vaapi=va:<QsvDevice>,driver=iHD -init_hw_device qsv=qs@va
-filter_hw_device qs -hwaccel vaapi`) and false uses `-hwaccel qsv` with `<codec>_qsv`.
`VaapiDevice` is passed as `-vaapi_device`; nvenc uses `-init_hw_device cuda=cu:0 -filter_hw_device cu`;
v4l2m2m uses the explicit `<codec>_v4l2m2m` decoder, while amf, rkmpp and videotoolbox select their
`-hwaccel` by name. Frames are downloaded to system memory (no `-hwaccel_output_format`), both when
the encoder is software and when it is a hardware encoder (`DIV-60`): the software deinterlace,
subtitle and scale filters therefore keep working unchanged, and the VAAPI/QSV encoder uploads the
frames itself (see the hardware encoding section below).

A selected hardware decoder is checked once per job before ffmpeg starts: the ffmpeg build must list
the hwaccel/decoder (`-hwaccels`/`-decoders`) and, on Linux, its device node must exist. If either is
missing the job falls back to software decoding, logs the reason once per job (not per segment), and
produces the same command line as `none`; the missing device or decoder never fails the request.

`HardwareAccelerationType` accepts the eight reference names on save (`none`, `amf`, `qsv`, `nvenc`,
`vaapi`, `rkmpp`, `videotoolbox`, `v4l2m2m`); unknown names and names that are ffmpeg hwaccel spellings
rather than operator choices (`cuda`, `drm`, ...) are refused (`admin.config.R7`/`R8`). The reference
accepts the same eight names even when its ffmpeg lacks the decoder, so capability is a per-job fallback
rather than a save-time rejection.

**Hardware encoding (issue #84).** `EnableHardwareEncoding` (default true) lets an encode use the
accelerator's hardware encoder when `HardwareAccelerationType` names one and the target codec has an
encoder on that accelerator:

| Target | Hardware encoders |
|---|---|
| h264 | `h264_nvenc`, `h264_vaapi`, `h264_qsv`, `h264_amf`, `h264_rkmpp`, `h264_videotoolbox`, `h264_v4l2m2m` |
| hevc | `hevc_nvenc`, `hevc_vaapi`, `hevc_qsv`, `hevc_amf`, `hevc_rkmpp`, `hevc_videotoolbox` |
| av1 | `av1_nvenc`, `av1_vaapi`, `av1_qsv`, `av1_amf` |

A target without an encoder in that table stays on the software encoder (`libx264`, `libx265`; software
AV1 is `libsvtav1` with preset 10 and the measured `svtav1-params`). `HardwareAccelerationType=none` or
`EnableHardwareEncoding=false` writes exactly the command line this server wrote before, whatever the
other hardware fields say. The encoder arguments follow the command lines the reference 12.2 logs for
the same page settings:

- The capped rate is `-b:v <n> -maxrate <n> -bufsize <2n>` for every hardware encoder except QSV, which
  writes `-b:v b -maxrate b+1 -rc_init_occupancy 2b -bufsize 4b` (a zero rate is floored at 1000).
- NVENC maps `EncoderPreset` to `p1`-`p7` (`auto`/`veryfast`/`superfast`/`ultrafast` are `p1`, then
  `faster` `p2`, `fast` `p3`, `medium` `p4`, `slow` `p5`, `slower` `p6`, `veryslow` `p7`) and adds
  `-spatial-aq 1 -aq-strength 15` for HEVC and AV1.
- VAAPI writes `-rc_mode VBR`, adds `-sei -a53_cc` for H.264/HEVC, uses `-vaapi_device <VaapiDevice>`
  and uploads with `format=nv12,hwupload_vaapi`; it has no preset flag.
- QSV maps the preset (`auto`, `ultrafast`, `superfast` and `veryfast` become `veryfast`), adds
  `-mbbrc 1` for H.264/HEVC and accepts system-memory frames as `format=nv12`. Its
  `EnableIntelLowPowerH264HwEncoder` and `EnableIntelLowPowerHevcHwEncoder` switches add
  `-low_power 1` for that codec only (AV1 has no low-power switch). The device is initialised with the
  qsv-on-vaapi pair (`-init_hw_device vaapi=va:<QsvDevice>,driver=iHD -init_hw_device qsv=qs@va
  -filter_hw_device qs`, the vendor-id form when `QsvDevice` is empty).
- AMF maps the preset to `-quality speed|balanced|quality` (`slow`/`slower`/`veryslow` are `quality`,
  `medium` `balanced`, the rest `speed`), writes `-vbaq 1 -rc cbr -qmin 0 -qmax 32` for H.264 and
  HEVC, and `-aq_mode caq -header_insertion_mode gop` for AV1; HEVC also gets
  `-header_insertion_mode gop -gops_per_idr 1`.
- V4L2 is H.264 only and requires a width divisible by 64 (the scale filter rounds to 64); HEVC and
  AV1 targets fall back to the software encoder. HEVC outputs carry `-tag:v hvc1` on the encoders
  that take it.
- NVENC and QSV initialise their device before the input (`-init_hw_device cuda=cu:0
  -filter_hw_device cu` for NVENC) even when the source is decoded in software. Hardware encodes use
  `-g <frames> -keyint_min <frames>` with the source frame rate times the segment length (25 fps with
  3 s segments is 75; 6 s is 150) where the encoder exposes it, or `-force_key_frames` when the frame
  rate is unknown; VAAPI, AMF HEVC and V4L2 also force the segment boundaries.
- `H264Crf` and `H265Crf` stay software-only: measured on 12.2, the hardware encoders take the bit-rate
  and rate-control flags above and never write `-crf`, `-cq`, `-global_quality` or `-qp`.

A selected hardware encoder is checked once per job before ffmpeg starts: its name must be in the
build's `-encoders` list and, on Linux, its device node must exist. A missing encoder or device logs one
line and falls back to the software encoder. A hardware encoder that fails after starting is retried
in software inside the same job: partial output is removed, the restarted process begins at the last
segment written, the software command is appended to `ffmpeg.log`, and the client keeps waiting on the
same job instead of seeing a dead playlist. The retry happens once per job. `EnableHardwareEncoding=false`
also keeps hardware decoding selected (frames in system memory) when the accelerator serves the source.

**Tone mapping (issue #85).** A re-encoded HDR source for an SDR target is tone mapped when
`EnableTonemapping` is true. The decision layer marks the source range (`VideoSourceHDR`, from the
stream's `VideoRange`) and the target range (`Decision.VideoRange`, which is `SDR` for `ModeTranscode`
because the HLS master advertises `VIDEO-RANGE=SDR` and the source range for a copied video). An SDR
source, a copied video or `EnableTonemapping=false` keeps the command line this server always wrote;
the reference 12.2 software/AMF/RKMPP/V4L2/VideoToolbox paths write `tonemapx` even with the switch
off, which is recorded as `DIV-61`.

The selected chain follows the reference 12.2 command lines measured for the same page settings:

| Path | Filter chain after `setparams` + scale |
|---|---|
| software / no hardware tone-map filter | `tonemapx=tonemap=<algo>:desat=<d>:peak=<p>:t=bt709:m=bt709:p=bt709:format=yuv420p[:param=<param>][:range=tv\|pc]` |
| NVENC with hardware encoding | `format=p010le,hwupload=derive_device=cuda,tonemap_cuda=format=yuv420p:p=bt709:t=bt709:m=bt709:tonemap=<algo>:peak=<p>:desat=<d>[:tonemap_mode=max\|rgb\|lum\|itp][:param=...][:range=...]` |
| VAAPI with hardware encoding | `format=yuv420p10le,hwupload=derive_device=opencl,tonemap_opencl=format=nv12:...same parameters...,hwdownload,format=nv12,hwupload_vaapi` (with `-init_hw_device opencl=ocl:0.0 -filter_hw_device ocl`) |
| QSV without VPP | same OpenCL chain ending `,hwdownload,format=nv12` (with `opencl=ocl@va` and `-filter_hw_device ocl`) |
| QSV VPP (`EnableVppTonemapping`, hardware decoding active) | `procamp_vaapi=b=<brightness>[:c=<contrast>],tonemap_vaapi=format=nv12:p=bt709:t=bt709:m=bt709:extra_hw_frames=32`, ending `hwmap=derive_device=qsv,format=qsv` for a QSV encoder or `hwmap=mode=read,format=nv12` for software, scaled by `scale_vaapi` when needed |
| VideoToolbox on macOS (`EnableVideoToolboxTonemapping`) | the platform tone-map filter with the same parameter set |

`setparams` carries the source picture's own colour tags (`bt2020`/`smpte2084`/`bt2020nc` for HDR10,
`arib-std-b67` for HLG) instead of the `bt709` tags of the untone-mapped chain. The algorithm is one
of `none`, `clip`, `linear`, `gamma`, `reinhard`, `hable`, `mobius` or `bt2390` (default `bt2390`);
`TonemappingMode` applies to the CUDA/OpenCL tone mappers (omitted when `auto`, ignored by the
software `tonemapx`); `TonemappingRange` writes `range=tv|pc` only when not `auto`; `TonemappingParam`
writes `param=` only when non-zero; desaturation and peak are always written. QSV VPP applies VPP
brightness/contrast in `procamp_vaapi` (contrast omitted when 1) and ignores the algorithm/mode/range
because that filter does not take them; when hardware decoding is not available QSV falls back to the
OpenCL chain. A burned-in subtitle keeps the software chain so the existing overlay graph still
composes. Hardware acceleration paths that are not available fall back through the existing hardware
preflight or the software encoder retry.

**Device-gated proof (issue #86).** The hardware paths are proved by a table-driven matrix in
`internal/transcode/hwmatrix_test.go`: `HardwareAccelerationType` x source codec x path (decode only,
encode only, both, tone mapping). A hardware case runs only when `TINYFIN_HWACCEL_TEST` names its
accelerator (comma-separated names or `all`); without it the whole hardware matrix is skipped on a
CPU-only host with a message naming the variable. Each active case synthesizes a tiny input with the
ffmpeg encoder for that codec, skips when the host lacks the required source encoder, hwaccel, decoder
or device, and then asserts that the job starts, writes non-empty segments and that its `ffmpeg.log`
names the expected hardware component (`cuda`, `cuvid`, `qsv`, `vaapi`, `v4l2m2m`, `nvenc`, `rkmpp`,
`amf` or `videotoolbox`) and, for encode rows, the selected hardware encoder (`h264_nvenc`,
`hevc_nvenc`, `av1_nvenc`, `h264_vaapi`, `h264_qsv`, `h264_amf`, `h264_v4l2m2m`, ...). Encode rows
target the source codec when it is H.264, HEVC or AV1, so hardware HEVC and AV1 encoders are exercised
too. A fallback after start is a failure unless ffmpeg's own error says the GPU or driver lacks that
codec feature (for example AV1 on a Pascal card); those rows skip with the capability message, after
proving the software retry produced segments, so a silent fallback caused by a server bug cannot pass.
`none` is a first-class case in `TestHardwarePathNoneGoldenArguments`: a golden argument test
asserts that the default accelerator writes the exact command line this server wrote before the
hardware settings existed, even when every hardware field is set. Run the matrix on a host with an
accelerator with, for example, `TINYFIN_HWACCEL_TEST=nvenc go test ./internal/transcode/...`. The
decode, encode, decode+encode and tone-mapping rows are active; the tone-mapping row synthesizes a
neutral HDR10 HEVC source, asserts the expected tone-map filter token and compares a decoded segment
frame's RGB sample with the expected SDR value (near 173/255, neutral). CI runs only the software
cases (the golden arguments, the fake-ffmpeg tests, the real-ffmpeg software tone-map sample and the
real-ffmpeg smoke test); it leaves `TINYFIN_HWACCEL_TEST` unset.

Every job writes its `ffmpeg.log` in the job directory with the full command line as its first line
(`command: <ffmpeg> <arguments...>`), followed by ffmpeg's own stdout/stderr. The command line is what
the matrix checks for the selected hardware component, and it lets an operator reproduce a failed job
verbatim.

The stock Transcoding page (`#/dashboard/playback/transcoding`) mirrors that matrix: all eight
accelerator choices, the codec boxes the chosen accelerator supports, the 10-bit and HEVC RExt gates,
the NVENC/QSV decoder switches, the VAAPI/QSV device fields, the hardware-encoding block (including
the QSV low-power switches) and tone-mapping controls appear only where the server honours them.
`e2e/tests/transcoding-ui.spec.ts` drives every accelerator against a real jellyfin-web build, saves a
QSV configuration through the page (including `EnableHardwareEncoding`, the low-power switches, the
device field, codec gates, decoder flavour and the tone-mapping switches), checks that
`GET /System/Configuration/encoding` and a reload render it back, and asserts the mobile layout stays
inside the viewport. `AllowHevcEncoding` and `AllowAv1Encoding` gate the *server's own* choice of encoder, not a codec
the client names in the URL: the reference still encodes a requested `hevc` or `av1` target with both
switches off (measured), so the gate belongs to the device-profile decision (issue #76).
`HlsAudioSeekStrategy` was measured to write the same arguments for both of its values.

**Track selection and burn-in.** The selected audio stream is mapped by its index in the file
(`-map 0:N`; external subtitle files are listed first in a media source, so the file index is the
source index minus their count). A subtitle delivered by `Encode` needs a re-encoded picture and
is rendered with libass's `subtitles` filter (text, embedded via `si=` or a sidecar file) at the
source resolution before the scale, or with `overlay` (bitmap PGS/DVD/DVB). The cue times are
shifted around the filter when the job starts at an offset. libass needs fonts: the system's
through fontconfig (the container image must ship a font package), or a directory given with
`-fonts-dir` / `TINYFIN_FONTS_DIR`; the reference's fallback-font setting is not read. A job is
keyed by the item and the selection (codecs, tracks, subtitle method), so choosing another track in
a play session starts a new job and stops the one it replaces.

**Segment plan for a copied picture.** An encoded picture is cut on the `SegmentLength` grid, so its
playlist is arithmetic and needs nothing from the file. A copied picture in Matroska has to be cut where
the file already has key frames, so the playlist needs to know where they are — and the cost of finding
out is the first frame's delay. They are read from the container's own index (the `Cues` element, through
the `SeekHead` when the index is not in front of the media): the cues name the clusters, each of those
clusters is opened for the exact time of its video key frame, and nothing else of the file is touched, so
the cost follows the number of key frames and not the size of the file. The packet sweep with `ffprobe`
(a header of every packet in the file) stays as the fallback for a file without an index, and the answer
is kept in the catalog's `keyframe_data` table by item, size and modification time, so it survives a
restart and a container recreate. Measured on a 3.3 GB film with 988 key frames: 112 ms against 8.5 s
for the sweep, the same times to the millisecond; on a cold spinning array the scattered reads cost more
(2.4–14 s on twelve films, still three to six times the sweep on the large ones) and are paid once.

**A job whose client went away.** The job outlives the request that started it, so something has to end it
when nobody is reading: a closed tab, a dropped connection, a pause nobody comes back from. The reference
re-arms a 60-second timer on every request and kills the job when it fires, whether or not the job is
suspended by the throttler. This server counts any playlist, initialization-segment or segment request
(`Job.Touch`) and, on the same 60 seconds, resumes a throttled encoder, kills it and removes the directory
(`Manager.killIdle`). A suspended abandoned job therefore lives 60 s here against roughly eight and a half
minutes there, where the throttler keeps re-arming the timer — recorded in `playback.encodings.R3`. A client
that comes back is served as if it had stopped the play session itself: the next segment request starts a new
job at that position (`playback.encodings.R2`).

Three lifecycle guards keep abandoned streams from piling up. `POST /Sessions/Playing/Stopped` ends the HLS
jobs and progressive streams of the report's `PlaySessionId` immediately (the job key carries the item,
device, session and stream parameters, so the item id alone is not the job key);
`DELETE /Videos/ActiveEncodings` ends a session's jobs the same way (`playback.encodings.R1`). The
active-encoding and per-session maps drop an entry as soon as its job stops, is evicted or expires through the
idle watchdog. Finally, at most `-max-transcodes` HLS jobs (default 8, `TINYFIN_MAX_TRANSCODES`; a negative
value disables the cap) may run at once: a new job over the limit stops the job no client has asked anything
from for the longest time (least recently touched, resuming it first if the throttler suspended it), removes
its output directory and logs one line (`DIV-62`). The cap protects a client that zaps quickly through
streams: even with the 60-second idle window, each abandoned HEVC transcode holds a full frame pipeline in
memory (a local probe measured about 260 MiB per job, 3.1 GiB across 12 rapid switches), and an unbounded
burst could exhaust the host before the timers fire. A later segment request for an evicted job starts a new
one at that segment like any other seek (`playback.encodings.R2`).

Because this role is stateless per request (`02`, `03`), nothing about scaling it out later
requires touching the decision logic above it — adding a second transcode worker is a deployment
change, not a code change, exactly per decision **D6**.

## Trickplay

Seek-preview thumbnails, pre-generated after the scan and served as sprite sheets — this is a
scan-time concern more than a playback-time one. Implemented in `internal/trickplay` (behavior in
`contract/specs/trickplay.md`): opt-in per library, one single-threaded ffmpeg at a time by default
(`-trickplay-concurrency`), incremental by file size and mtime, stored under `<data dir>/trickplay`.
Hardware acceleration is not used.
