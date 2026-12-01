//go:build !unix

package trickplay

// setProcessPriority is a no-op where the process priority classes the page
// offers do not map to a nice value.
func setProcessPriority(_, _ int) {}
