//go:build !unix

package jobprocess

import "log/slog"

type guardClient struct{}

func guardApplicable() bool                            { return false }
func newGuardClient(string, *slog.Logger) *guardClient { return nil }
func (*guardClient) add(int) error                     { return nil }
func (*guardClient) del(int)                           {}
