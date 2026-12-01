package office

import "log/slog"

func checkPPTContext(z *archive) bool {
	if z.outputErr != nil {
		return true
	}
	if z.ctx == nil {
		return false
	}
	if err := checkDocumentContext(z.ctx); err != nil {
		z.outputErr = err
		slog.Info("office presentation rendering stopped at shape deadline", "module", "artifactpreview.office", "cause", err.Error(), "receipt", true)
		return true
	}
	return false
}
