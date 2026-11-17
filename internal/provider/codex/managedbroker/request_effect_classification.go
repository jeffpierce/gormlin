package managedbroker

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
)

func mutatingMethod(method string) bool {
	switch method {
	case appserver.MethodThreadStart, appserver.MethodThreadResume, appserver.MethodThreadSettingsUpdate, appserver.MethodThreadCompactStart, appserver.MethodTurnStart, appserver.MethodTurnSteer, appserver.MethodTurnInterrupt:
		return true
	}
	return false
}

func definitiveRefusal(err error) bool {
	var rpc *appserver.CapturedAuthError
	if !errors.As(err, &rpc) {
		return false
	}
	return rpc.Code == -32600 || rpc.Code == -32601 || rpc.Code == -32602 || rpc.Cause == "method_refused"
}

// DefinitiveRefusal exposes the broker's exact no-effect classification to
// host outcome owners without duplicating its protocol rules.
func DefinitiveRefusal(err error) bool { return definitiveRefusal(err) }

// answeredResumeRefusal is Codex answering thread/resume with an error, whatever
// its code: the thread was not resumed and no turn ran, so there is no effect
// to reconcile and the thread is not fenced. A lost reply still is.
func answeredResumeRefusal(method string, err error) bool {
	if method != appserver.MethodThreadResume {
		return false
	}
	var rpc *appserver.CapturedAuthError
	return errors.As(err, &rpc) && rpc.Code != 0 && rpc.Cause != "request_canceled"
}
