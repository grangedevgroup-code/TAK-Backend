package server

import (
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
)

// Standard TAK ports used as defaults when the configuration leaves one unset.
const (
	defaultTCPPort            = 8087
	defaultTCPAltPort         = 8088
	defaultTLSPort            = 8089
	defaultHTTPPort           = 8080
	defaultHTTPSPort          = 8443
	defaultEnrollPort         = 8446
	defaultWebSocketPort      = 8090
	defaultAPIPort            = 19023
	defaultFedPackagesPort    = 8444
	defaultFedTokenPort       = 9002
	defaultSAMulticastGroup   = "239.2.3.1:6969"
	defaultChatMulticastGroup = "224.10.10.1:17012"
	chatMulticastPort         = 17012
	minUnprivilegedPort       = 1024
)

// Timing and size limits shared by several listeners and bridges.
const (
	oneDay              = 24 * time.Hour
	wsPingInterval      = 25 * time.Second
	wsSilenceLimit      = 3 * wsPingInterval
	wsWriteTimeout      = 20 * time.Second
	tlsHandshakeTimeout = 20 * time.Second
	remoteCallTimeout   = 20 * time.Second
	maxUDPBytes         = 65536
	maxChatChars        = 2000
	minRSAKeyBits       = 2048
)

// Limits on names and text stored by the server.
const (
	maxNameChars     = 255
	maxFileNameChars = 200
	maxValueBytes    = 8192
	tokenIDBytes     = 12

	// Short hash prefixes used as readable file names and ids.
	shortHashChars = 12
)

// Retrying a port that a stopped listener still holds.
const (
	portRetryAttempts = 20
	portRetryPause    = 100 * time.Millisecond
	acceptRetryPause  = 50 * time.Millisecond
)

// Federation v1 and v2 listen on these ports unless configured otherwise.
const (
	defaultFedV1Port = 9000
	defaultFedV2Port = 9001
)

// maxHTTP2PartBytes limits each frame and the headers of a request over HTTP/2, which arrive before anybody has signed in.
const maxHTTP2PartBytes = memory.SmallBytes
