package main

import "time"

// How long the command line tools wait on the server, the service manager and network joins.
const (
	serverAnswerTimeout = 20 * time.Second
	pollInterval        = 500 * time.Millisecond
	dataPrepTimeout     = 45 * time.Second
	serviceStopTimeout  = 30 * time.Second
	networkJoinTimeout  = 90 * time.Second
	childStopTimeout    = 25 * time.Second
	maxRestartBackoff   = 30 * time.Second

	// How long a new server process waits for an older one to release the data folder.
	previousServerWait = 90 * time.Second
	restartWait        = 30 * time.Second

	maxShownErrorChars = 300
	logTailLines       = 15
)
