//go:build unix

package guard

import "syscall"

// openFileLimit is how many files and connections this program may have open, or zero when that is unknown.
func openFileLimit() uint64 {
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		return 0
	}
	return uint64(limit.Cur)
}
