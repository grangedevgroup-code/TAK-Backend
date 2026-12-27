//go:build !linux

package guard

import "net"

// limitUnsent does nothing because only Linux counts what clients have not read yet as memory of a container.
func limitUnsent(*net.TCPConn, int) error { return nil }
