package meshtastic

// Field numbers of the Meshtastic protobuf messages, one group per message.
const (
	envelopePacket    = 1
	envelopeChannelID = 2
	envelopeGatewayID = 3
)

const (
	packetFrom      = 1
	packetTo        = 2
	packetChannel   = 3
	packetDecoded   = 4
	packetEncrypted = 5
	packetID        = 6
	packetRxTime    = 7
	packetHopLimit  = 9
	packetWantAck   = 10
	packetViaMQTT   = 14
	packetHopStart  = 15
)

const (
	dataPortnum   = 1
	dataPayload   = 2
	dataDest      = 4
	dataSource    = 5
	dataRequestID = 6
	dataReplyID   = 7
	dataEmoji     = 8
)

const (
	positionLatitude    = 1
	positionLongitude   = 2
	positionAltitude    = 3
	positionTime        = 4
	positionGroundSpeed = 15
	positionGroundTrack = 16
	positionSatsInView  = 19
)

const (
	userID        = 1
	userLongName  = 2
	userShortName = 3
	userHWModel   = 5
	userRole      = 7
)

const (
	telemetryDeviceMetrics = 2
)

const (
	deviceMetricsBattery = 1
	deviceMetricsVoltage = 2
	deviceMetricsUptime  = 5
)

const (
	takPacketCompressed = 1
	takPacketContact    = 2
	takPacketGroup      = 3
	takPacketStatus     = 4
	takPacketPLI        = 5
	takPacketChat       = 6
	takPacketDetail     = 7
)

const (
	takContactCallsign       = 1
	takContactDeviceCallsign = 2
)

const (
	takGroupRole = 1
	takGroupTeam = 2
)

const (
	takStatusBattery = 1
)

const (
	takPLILatitude  = 1
	takPLILongitude = 2
	takPLIAltitude  = 3
	takPLISpeed     = 4
	takPLICourse    = 5
)

const (
	takChatMessage    = 1
	takChatTo         = 2
	takChatToCallsign = 3
)
