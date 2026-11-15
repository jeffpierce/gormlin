//go:build windows || darwin || linux

package cef

import "fmt"

// Native identities are process-local, host-qualified and never native pointers.
type BrowserKey struct {
	epoch, token uint64
	handle       Handle
}

func (k BrowserKey) Valid() bool    { return k.epoch != 0 && k.token != 0 }
func (k BrowserKey) Handle() Handle { return k.handle }
func (k BrowserKey) String() string { return fmt.Sprintf("%d:%d", k.epoch, k.token) }

type SecureGeneration struct{ epoch, token uint64 }

func (g SecureGeneration) Valid() bool    { return g.epoch != 0 && g.token != 0 }
func (g SecureGeneration) String() string { return fmt.Sprintf("%d:%d", g.epoch, g.token) }

type ShutdownIdentity struct{ epoch, sequence uint64 }

func (i ShutdownIdentity) String() string { return fmt.Sprintf("%d:%d", i.epoch, i.sequence) }

type ClosePurpose string

const (
	CloseVisible          ClosePurpose = "visible"
	CloseHostShutdown     ClosePurpose = "host_shutdown"
	CloseSecureRetirement ClosePurpose = "secure_retirement"
	CloseBlankAppPopup    ClosePurpose = "blank_app_popup"
	CleanupUnpresented    ClosePurpose = "cleanup_unpresented"
)

type LifecyclePhase string

const (
	HostRunning       LifecyclePhase = "running"
	HostClosing       LifecyclePhase = "closing"
	HostNativeStarted LifecyclePhase = "native_started"
	HostRetired       LifecyclePhase = "retired"
)

type NativeOwnership string

const (
	NativePending     NativeOwnership = "pending"
	NativeTransferred NativeOwnership = "transferred"
	NativeRetired     NativeOwnership = "retired"
)
