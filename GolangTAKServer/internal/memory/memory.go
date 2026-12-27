// Package memory limits what clients can make the server keep in memory.
package memory

import (
	"math"
	"runtime/debug"
	"sync/atomic"
)

// How the memory of the server is divided in percent, which leaves the rest for the work itself.
const (
	readingPercent     = 20
	waitingPercent     = 12
	newestPercent      = 12
	alertsPercent      = 2
	offlineChatPercent = 3
	liveVideoPercent   = 7
	connectionsPercent = 28
	searchPercent      = 5
	missionCopyPercent = 5
	wholePercent       = 100
)

const (
	// assumedTotalBytes is used until SetTotal tells how much there is.
	assumedTotalBytes = 2 << 30
	// collectAtPercent is how full the memory gets before unused parts are collected without delay, which leaves room for what the system keeps for connections.
	collectAtPercent = 75
	// connectionBytes is about what a connection takes with its buffers and encryption while nothing is sent.
	connectionBytes = 80 << 10
)

var total atomic.Int64

var (
	// Reading is for messages and requests that are being received or handled.
	Reading = newBudget()
	// Waiting is for everything on its way to devices, browsers and other servers.
	Waiting = &Pool{}
	// LiveVideo is for the newest pictures of live video, which browsers start with.
	LiveVideo = &Pool{}
)

func init() { Divide(assumedTotalBytes) }

// Total is how much memory is shared out.
func Total() int64 { return total.Load() }

// Divide shares out this many bytes.
func Divide(bytes int64) {
	total.Store(bytes)
	Reading.setMost(share(readingPercent))
	Waiting.most.Store(share(waitingPercent))
	LiveVideo.most.Store(share(liveVideoPercent))
}

func share(percent int64) int64 { return total.Load() / wholePercent * percent }

// SetTotal divides this much memory, or less when the GOMEMLIMIT setting allows less, and collects unused memory in time to stay within it.
func SetTotal(bytes int64) {
	const askOnly = -1
	set := debug.SetMemoryLimit(askOnly)
	isSetByOperator := set != math.MaxInt64 && set != collectAt(total.Load())
	if isSetByOperator {
		bytes = min(bytes, set)
	}
	if bytes <= 0 {
		return
	}
	Divide(bytes)
	if !isSetByOperator {
		debug.SetMemoryLimit(collectAt(bytes))
	}
}

func collectAt(bytes int64) int64 { return bytes / wholePercent * collectAtPercent }

// NewestEventsBytes is the most that the newest event of every object may take.
func NewestEventsBytes() int64 { return share(newestPercent) }

// SearchBytes is the most that the results of one search may take.
func SearchBytes() int64 { return share(searchPercent) }

// MissionCopiesBytes is the most that the copies of objects in missions may take.
func MissionCopiesBytes() int64 { return share(missionCopyPercent) }

// AlertsBytes is the most that open emergency alerts may take.
func AlertsBytes() int64 { return share(alertsPercent) }

// OfflineChatBytes is the most that chat messages for people who are not connected may take.
func OfflineChatBytes() int64 { return share(offlineChatPercent) }

// MostConnections is how many connections fit in the memory set aside for them.
func MostConnections() int { return int(share(connectionsPercent) / connectionBytes) }
