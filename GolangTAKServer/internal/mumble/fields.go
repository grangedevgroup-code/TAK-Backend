package mumble

// Field numbers of the Mumble protocol messages, one group per message.
const (
	userStateSession      = 1
	userStateActor        = 2
	userStateName         = 3
	userStateChannel      = 5
	userStateMute         = 6
	userStateDeaf         = 7
	userStateSelfMute     = 9
	userStateSelfDeaf     = 10
	userStateComment      = 14
	userStateListenAdd    = 21
	userStateListenRemove = 22
)

const (
	userRemoveSession = 1
	userRemoveActor   = 2
	userRemoveReason  = 3
)

const (
	channelRemoveChannel = 1
)

const (
	channelStateChannel         = 1
	channelStateParent          = 2
	channelStateName            = 3
	channelStateDescription     = 5
	channelStatePosition        = 9
	channelStateEnterRestricted = 12
	channelStateCanEnter        = 13
)

const (
	versionV1        = 1
	versionRelease   = 2
	versionOS        = 3
	versionOSVersion = 4
	versionV2        = 5
)

const (
	pingTimestamp = 1
	pingGood      = 2
	pingLate      = 3
	pingLost      = 4
	pingResync    = 5
)

const (
	authenticateUsername = 1
	authenticatePassword = 2
	authenticateOpus     = 5
)

const (
	rejectType   = 1
	rejectReason = 2
)

const (
	cryptSetupKey         = 1
	cryptSetupClientNonce = 2
	cryptSetupServerNonce = 3
)

const (
	codecVersionAlpha       = 1
	codecVersionBeta        = 2
	codecVersionPreferAlpha = 3
	codecVersionOpus        = 4
)

const (
	serverSyncSession      = 1
	serverSyncMaxBandwidth = 2
	serverSyncWelcome      = 3
	serverSyncPermissions  = 4
)

const (
	serverConfigMaxBandwidth       = 1
	serverConfigWelcome            = 2
	serverConfigAllowHTML          = 3
	serverConfigMessageLength      = 4
	serverConfigImageMessageLength = 5
	serverConfigMaxUsers           = 6
	serverConfigRecordingAllowed   = 7
)

const (
	permissionQueryChannel     = 1
	permissionQueryPermissions = 2
)

const (
	userStatsSession       = 1
	userStatsOnlineSeconds = 16
	userStatsIdleSeconds   = 17
	userStatsOpus          = 19
)

const (
	requestBlobUserComment        = 2
	requestBlobChannelDescription = 3
)

const (
	permissionDeniedPermission = 1
	permissionDeniedChannel    = 2
	permissionDeniedSession    = 3
	permissionDeniedReason     = 4
	permissionDeniedType       = 5
)

const (
	voiceTargetID      = 1
	voiceTargetTargets = 2
)

const (
	targetSession  = 1
	targetChannel  = 2
	targetChildren = 5
)

const (
	textMessageActor   = 1
	textMessageSession = 2
	textMessageChannel = 3
	textMessageTree    = 4
	textMessageMessage = 5
)

// Why a client was refused at sign-in.
const (
	rejectInvalidUsername = 2
	rejectWrongPassword   = 3
	rejectUsernameInUse   = 5
	rejectServerFull      = 6
)

// Why a request was denied.
const (
	denyPermission  = 1
	denyTextTooLong = 4
)

// The codec id clients expect for the CELT alpha bitstream, and version 1.4.0 in the newer version format.
const (
	celtAlphaBitstream = -2147483637
	serverVersionV2    = 1<<48 | 4<<32
)
