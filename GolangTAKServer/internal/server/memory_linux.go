//go:build linux

package server

import (
	"math"
	"os"
	"path"
	"strconv"
	"strings"
)

// Where Linux tells how much memory a service or container may use, in its newer and its older form.
const (
	controlGroups       = "/sys/fs/cgroup"
	ownControlGroup     = "/proc/self/cgroup"
	newerGroupPrefix    = "0::"
	newerLimitFile      = "memory.max"
	olderContainerLimit = "memory/memory.limit_in_bytes"
)

// memoryLimit is the smallest limit set for this service or container or anything around it, or zero without one.
func memoryLimit() uint64 { return limitIn(controlGroups, ownControlGroup) }

func limitIn(groups, ownGroup string) uint64 {
	limit := readLimit(path.Join(groups, olderContainerLimit))
	own, err := os.ReadFile(ownGroup)
	if err != nil {
		return limit
	}
	for line := range strings.Lines(string(own)) {
		group, isNewer := strings.CutPrefix(strings.TrimSpace(line), newerGroupPrefix)
		if !isNewer {
			continue
		}
		for group = path.Clean("/" + group); ; group = path.Dir(group) {
			limit = smallerLimit(limit, readLimit(path.Join(groups, group, newerLimitFile)))
			if group == "/" {
				break
			}
		}
	}
	return limit
}

// readLimit reads a limit from a file, which is zero when there is none.
func readLimit(file string) uint64 {
	text, err := os.ReadFile(file)
	if err != nil {
		return 0
	}
	limit, err := strconv.ParseUint(strings.TrimSpace(string(text)), 10, 64)
	if err != nil || limit > math.MaxInt64/2 {
		return 0
	}
	return limit
}

func smallerLimit(a, b uint64) uint64 {
	if a == 0 || b == 0 {
		return max(a, b)
	}
	return min(a, b)
}
