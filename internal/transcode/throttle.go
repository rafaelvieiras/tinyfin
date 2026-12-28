package transcode

import (
	"os"
	"path/filepath"
	"time"
)

// Throttling, measured on the reference (issue #78). The reference compares
// the encoder's position with the position the client last played and suspends
// the encoder while the difference is larger than the target gap, which is
// max(ThrottleDelaySeconds, 60) seconds — a delay of 10, 20 or 45 all give a
// 60-second target, 61 gives 61 and 120 gives 120. The check runs every 5
// seconds, so a fast encoder overshoots the target by whatever it writes in
// that window before it is stopped. With EnableThrottling off nothing is ever
// suspended.
const (
	// throttleCheckInterval is how often a throttled job compares its
	// encoder position against the client's (the reference's own cadence,
	// read off its log lines).
	throttleCheckInterval = 5 * time.Second
	// throttleFloorSeconds is the smallest target gap the reference uses,
	// whatever ThrottleDelaySeconds says.
	throttleFloorSeconds = 60
)

// throttleTarget is the gap (ticks) allowed between the encoder and the
// client for a job whose server asks for delaySeconds.
func throttleTarget(delaySeconds int) int64 {
	secs := delaySeconds
	if secs < throttleFloorSeconds {
		secs = throttleFloorSeconds
	}
	return int64(secs) * ticksPerSecond
}

// shouldThrottle reports whether a job whose encoder is at encoderTicks with
// the client at clientTicks has to be suspended: the encoder is more than
// target ticks ahead of the client.
func shouldThrottle(encoderTicks, clientTicks, target int64) bool {
	return encoderTicks-clientTicks > target
}

// WatchClientPosition records how far the client has played. Segment
// requests are what advance it in practice: an HLS client asks for the next
// segment as it plays, and the reference resumes a throttled encoder as soon
// as the client is close enough to what was already encoded.
func (j *Job) WatchClientPosition(ticks int64) {
	if ticks < 0 {
		ticks = 0
	}
	j.mu.Lock()
	if ticks > j.clientTicks {
		j.clientTicks = ticks
	}
	remote := j.remote
	j.mu.Unlock()
	if remote != nil {
		remote.watch(j, ticks)
	}
}

// encoderTicks is how far the encoder has got: the end of the last segment it
// finished writing, plus the shift its timestamps carry (StartTicks is where
// it started reading, so the two are on the same scale as the client's
// position).
func (j *Job) encoderTicks() int64 {
	written := j.Written(j.ext)
	if written < 0 {
		return j.startTicks
	}
	if j.segmentSeconds <= 0 {
		return j.startTicks
	}
	// the last segment may be shorter than the target duration; it is the
	// one ffmpeg is on, so counting it whole only overestimates the gap by
	// less than one segment
	return j.startTicks + int64(written+1)*int64(j.segmentSeconds)*ticksPerSecond
}

// throttle runs the job's throttling loop until the job ends. A suspended
// encoder is resumed before the loop returns, so a job that is stopped while
// throttled still dies on a signal it cannot ignore.
func (m *Manager) throttle(j *Job) {
	target := throttleTarget(j.throttleDelay)
	t := time.NewTicker(throttleCheckInterval)
	defer t.Stop()
	for {
		select {
		case <-j.ctx.Done():
			j.resume()
			return
		case <-t.C:
			j.mu.Lock()
			client := j.clientTicks
			paused := j.paused
			j.mu.Unlock()
			want := shouldThrottle(j.encoderTicks(), client, target)
			switch {
			case want && !paused:
				j.suspend()
			case !want && paused:
				j.resume()
			}
		}
	}
}

// SweepOrphans removes the job directories of a previous run. A job directory
// is the whole output of one transcode (its playlist and segments), so a
// directory that exists when the manager is created is one nobody is serving:
// the process that wrote it is gone. The reference does the same in a
// scheduled "Clean Transcode Directory" task; here it happens at startup,
// which is when the leftovers exist.
func (m *Manager) SweepOrphans() error {
	entries, err := os.ReadDir(m.cfg.baseDir())
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		_ = os.RemoveAll(filepath.Join(m.cfg.baseDir(), e.Name()))
	}
	return nil
}
