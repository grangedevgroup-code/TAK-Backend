package server

import (
	"net"
	"syscall"
)

// setMulticastTTL sets how many routers a multicast message may cross.
func setMulticastTTL(conn *net.UDPConn, hops int) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var failed error
	err = raw.Control(func(fd uintptr) {
		failed = syscall.SetsockoptInt(syscall.Handle(fd), syscall.IPPROTO_IP, syscall.IP_MULTICAST_TTL, hops)
	})
	if err != nil {
		return err
	}
	return failed
}
