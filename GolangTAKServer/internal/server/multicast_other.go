//go:build !linux && !windows && !darwin && !dragonfly && !freebsd && !netbsd && !openbsd

package server

import (
	"errors"
	"net"
)

// setMulticastTTL reports that this system cannot limit how far a multicast message travels.
func setMulticastTTL(*net.UDPConn, int) error {
	return errors.New("this system does not support a multicast hop limit")
}
