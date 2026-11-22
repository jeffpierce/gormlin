package dom

import (
	"context"
	"errors"
)

type textOffsetKey struct{}

// WithTextOffset asks NativeReadPage (text format) for the page of readable
// text starting at this character offset. It rides the context so the
// QualifiedDOM adapters, which pass ctx straight through, need no new
// parameter. Offset 0 is the default and first page.
func WithTextOffset(ctx context.Context, offset int) context.Context {
	return context.WithValue(ctx, textOffsetKey{}, offset)
}

func textOffsetFrom(ctx context.Context) int {
	offset, _ := ctx.Value(textOffsetKey{}).(int)
	return offset
}

// maxTextOffset bounds an offset to what the paged walk could ever reach
// (the 320000-character raw scan limit), so a wild value fails fast.
const maxTextOffset = 1 << 20

func validTextOffset(format string, offset int) error {
	if offset < 0 || offset > maxTextOffset {
		return &NativeReadError{Code: "invalid_request", cause: errors.New("text offset out of range")}
	}
	if offset != 0 && format != "text" {
		return &NativeReadError{Code: "invalid_request", cause: errors.New("offset applies to format=text only")}
	}
	return nil
}
