package server

import (
	"math"
	"math/bits"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
)

const (
	// smallAddressSpaceBytes is what a 32-bit program can use safely, however much memory the computer has.
	smallAddressSpaceBytes = 1 << 30
	bitsOfLargeAddresses   = 64
)

// useMemoryOf divides the memory that this server may use on this computer or in its container.
func (s *Server) useMemoryOf(dir string) {
	total := readOSStats(dir).MemTotal
	if limit := memoryLimit(); limit > 0 && (total == 0 || limit < total) {
		total = limit
	}
	if bits.UintSize < bitsOfLargeAddresses {
		total = min(total, smallAddressSpaceBytes)
	}
	if total == 0 {
		s.log.Warn("the size of the memory is unknown; set GOMEMLIMIT to what the server may use")
	}
	memory.SetTotal(int64(min(total, math.MaxInt64)))
}
