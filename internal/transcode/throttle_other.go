//go:build !unix

package transcode

// suspend and resume are the Unix pair for an encoder that is too far ahead
// of its client; on a platform without Unix signals a job is never suspended
// (throttling is a housekeeping feature, never a correctness one).
func (j *Job) suspend() {}

func (j *Job) resume() {}
