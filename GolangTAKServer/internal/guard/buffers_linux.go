package guard

import (
	"net"
	"syscall"
)

// tcpNotSentLowat is the option TCP_NOTSENT_LOWAT of Linux, which has no name in the standard library.
const tcpNotSentLowat = 25

// limitUnsent sets how much Linux keeps for a client that reads slowly, where it would otherwise take several megabytes of a container's memory for each.
func limitUnsent(c *net.TCPConn, bytes int) error {
	raw, err := c.SyscallConn()
	if err != nil {
		return err
	}
	var refused error
	err = raw.Control(func(fd uintptr) {
		refused = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, tcpNotSentLowat, bytes)
	})
	if err != nil {
		return err
	}
	return refused
}
