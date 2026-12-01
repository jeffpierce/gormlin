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
		slog.Debug("office presentation rendering stopped at shape deadline", "module", "artifactpreview.office", "cause", err)
		return true
	}
	return false
}
