package appserver

import "github.com/jeffpierce/gormlin/internal/seam"

func (s *CapturedAuthSession) CodexExecutable() string {
	if s == nil || s.conn == nil {
		return ""
	}
	return s.conn.opts.Binary
}

var _ seam.CodexAuthLaunchTarget = (*CapturedAuthSession)(nil)
