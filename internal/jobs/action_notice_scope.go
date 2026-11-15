package jobs

import (
	"context"
	"log/slog"
)

type actionNoticeKey struct{}
type actionNotices struct{ notices []func() }

func actionNoticeContext(ctx context.Context) (context.Context, func()) {
	if ctx == nil {
		ctx = context.Background()
	}
	scope := &actionNotices{}
	return context.WithValue(ctx, actionNoticeKey{}, scope), func() { flushMutationNotices(scope.notices) }
}

func actionScopeAppend(ctx context.Context, notices ...func()) {
	if scope, ok := ctx.Value(actionNoticeKey{}).(*actionNotices); ok {
		scope.notices = append(scope.notices, notices...)
	} else {
		flushMutationNotices(notices)
	}
}

func (s *Store) actionScopedLog(ctx context.Context, level slog.Level, msg string, args ...any) {
	logger, captured := s.log, append([]any(nil), args...)
	actionScopeAppend(ctx, func() { logger.Log(context.Background(), level, msg, captured...) })
}

// Called only with s.mu held; the owner drains after all its outer leases.
func (s *Store) actionMutationLog(level slog.Level, msg string, args ...any) {
	logger, captured := s.log, append([]any(nil), args...)
	s.afterMutation(func() { logger.Log(context.Background(), level, msg, captured...) })
}
