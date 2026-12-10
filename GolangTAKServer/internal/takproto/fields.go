package takproto

// Field numbers of the TAK protocol and federation messages, one group per message.
const (
	takMessageControl        = 1
	takMessageEvent          = 2
	takMessageSubmissionTime = 3
	takMessageCreationTime   = 4
)

const (
	takControlMinVersion = 1
	takControlMaxVersion = 2
	takControlContactUID = 3
)

const (
	cotEventType       = 1
	cotEventAccess     = 2
	cotEventQoS        = 3
	cotEventOpex       = 4
	cotEventUID        = 5
	cotEventSendTime   = 6
	cotEventStart      = 7
	cotEventStale      = 8
	cotEventHow        = 9
	cotEventLat        = 10
	cotEventLon        = 11
	cotEventHae        = 12
	cotEventCe         = 13
	cotEventLe         = 14
	cotEventDetail     = 15
	cotEventCaveat     = 16
	cotEventReleasable = 17
)

const (
	detailXML               = 1
	detailContact           = 2
	detailGroup             = 3
	detailPrecisionLocation = 4
	detailStatus            = 5
	detailTakv              = 6
	detailTrack             = 7
)

const (
	contactEndpoint = 1
	contactCallsign = 2
)

const (
	groupName = 1
	groupRole = 2
)

const (
	precisionLocationGeopointSource = 1
	precisionLocationAltitudeSource = 2
)

const (
	statusBattery = 1
)

const (
	takvDevice   = 1
	takvPlatform = 2
	takvOS       = 3
	takvVersion  = 4
)

const (
	trackSpeed  = 1
	trackCourse = 2
)

const (
	fedEventEvent      = 1
	fedEventContact    = 2
	fedEventGroup      = 3
	fedEventProvenance = 4
	fedEventHops       = 5
	fedEventHopLimits  = 6
)

const (
	fedContactOperation     = 1
	fedContactUID           = 2
	fedContactCallsign      = 3
	fedContactPhone         = 4
	fedContactSip           = 5
	fedContactDirectConnect = 6
)

const (
	provenanceServerID   = 1
	provenanceServerName = 2
)

const (
	hopsMax     = 1
	hopsCurrent = 2
)

const (
	geoSendTime          = 1
	geoStart             = 2
	geoStale             = 3
	geoLat               = 4
	geoLon               = 5
	geoHae               = 6
	geoCe                = 7
	geoLe                = 8
	geoUID               = 9
	geoType              = 10
	geoHow               = 11
	geoOtherDetail       = 12
	geoBattery           = 13
	geoPrecisionGeopoint = 14
	geoPrecisionAltitude = 15
	geoSpeed             = 20
	geoCourse            = 21
	geoImage             = 22
	geoPtpUIDs           = 23
	geoPtpCallsigns      = 24
	geoFeedUID           = 25
	geoMissions          = 26
	geoAccess            = 27
	geoCaveat            = 28
	geoReleasable        = 29
	geoMissionGUIDs      = 31
)
