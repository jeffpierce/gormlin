package main

import "github.com/jeffpierce/gormlin/internal/singleinstance"

const restartInstancePayload = "singleinstance:restart"

// The staged executable is the successor. It asks the old instance to quit
// using only the exact profile's local activation route, then waits for the
// same ownership lock that every ordinary windowed launch must acquire. The
// wait is bounded. Only interactive launches can ask to end the old instance.
func (f cliFlags) takeoverMode() takeoverMode {
	mode := takeoverMode{prefix: "app.launch", payload: f.activationURI, unattended: !f.interactiveBoot()}
	if f.restartRunning {
		mode.prefix, mode.restart, mode.payload = "app.restart", true, restartInstancePayload
	} else if mode.payload == "" {
		mode.payload = singleinstance.FocusPayload
	}
	return mode
}
