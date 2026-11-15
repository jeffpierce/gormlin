package palace

import "context"

// sortForkValues is a cancellable stable merge sort. Temporary storage is
// charged before allocation, and no partial ordering is returned on failure.
func sortForkValues[T any](ctx context.Context, values []T, budget *forkBudget, bytesPerValue int64, key func(T) string) error {
	if len(values) < 2 {
		return ctx.Err()
	}
	if int64(len(values)) > (1<<62)/bytesPerValue {
		return projectionUnavailable("The Palace authority fork projection exceeds its retention bound.", CauseProjectionBoundExceeded)
	}
	if err := budget.take(len(values), int64(len(values))*bytesPerValue); err != nil {
		return err
	}
	buffer := make([]T, len(values))
	for width := 1; width < len(values); {
		for start := 0; start < len(values); start += 2 * width {
			middle := min(start+width, len(values))
			end := min(start+2*width, len(values))
			left, right := start, middle
			for at := start; at < end; at++ {
				if err := ctx.Err(); err != nil {
					return err
				}
				if right == end || (left < middle && key(values[left]) <= key(values[right])) {
					buffer[at] = values[left]
					left++
				} else {
					buffer[at] = values[right]
					right++
				}
			}
		}
		copy(values, buffer)
		if width > len(values)/2 {
			break
		}
		width *= 2
	}
	return ctx.Err()
}
