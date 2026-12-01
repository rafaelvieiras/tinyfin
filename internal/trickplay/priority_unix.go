//go:build unix

package trickplay

import (
	"log"
	"sync"
	"syscall"
)

// setProcessPriority applies a nice value to a running ffmpeg process. It is
// what the reference does with ProcessPriority: no ffmpeg argument carries it,
// and a host that refuses the change (a positive nice is not always allowed
// inside a container) only gets a debug line, never a failed job.
func setProcessPriority(pid, nice int) {
	if nice == 0 || pid <= 0 {
		return
	}
	if err := syscall.Setpriority(syscall.PRIO_PROCESS, pid, nice); err != nil {
		// One line per server, not per sheet: a container that refuses the
		// change refuses it for every extraction.
		priorityWarn.Do(func() {
			log.Printf("trickplay: process priority %d is not available here (%v); extraction keeps the default priority", nice, err)
		})
	}
}

// priorityWarn keeps the "this host refuses the priority" line to one.
var priorityWarn sync.Once
