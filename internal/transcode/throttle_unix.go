//go:build unix

package transcode

import "syscall"

// suspend stops the encoder's process (SIGSTOP) and resume lets it run again
// (SIGCONT). The reference suspends an encoder that is too far ahead in the
// same observable way — it stops producing segments until the client catches
// up — and this is the cheapest way to get that with a subprocess of our own:
// the kernel parks it, no bytes are lost, and the segment it was writing
// stays whole.
func (j *Job) suspend() {
	j.mu.Lock()
	if j.paused || j.pid <= 0 || j.done {
		j.mu.Unlock()
		return
	}
	j.paused = true
	pid := j.pid
	j.mu.Unlock()
	_ = syscall.Kill(pid, syscall.SIGSTOP)
}

func (j *Job) resume() {
	j.mu.Lock()
	if !j.paused {
		j.mu.Unlock()
		return
	}
	j.paused = false
	pid := j.pid
	j.mu.Unlock()
	_ = syscall.Kill(pid, syscall.SIGCONT)
}
