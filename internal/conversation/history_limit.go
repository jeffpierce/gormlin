package conversation

import "context"

type historyLimitKey struct{}

// WithHistoryLimit asks the next paged history read on ctx for at most n
// groups instead of the default page. A surface on a slow link (the phone
// view) uses it so its first screen is newest-first and small; older groups
// arrive through the ordinary older cursor. n <= 0 leaves the default.
func WithHistoryLimit(ctx context.Context, n int) context.Context {
	if n <= 0 {
		return ctx
	}
	return context.WithValue(ctx, historyLimitKey{}, n)
}

// historyLimit is the group count of one history page for ctx. A requested
// limit never exceeds the default page.
func historyLimit(ctx context.Context) int {
	if n, ok := ctx.Value(historyLimitKey{}).(int); ok && n > 0 && n < conversationHistoryLimit {
		return n
	}
	return conversationHistoryLimit
}
