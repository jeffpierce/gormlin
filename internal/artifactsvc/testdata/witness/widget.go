package widget

import "fmt"

// Widget is a small thing.
type Widget struct{ Name string }

func (w Widget) String() string {
	return fmt.Sprintf("widget %q", w.Name)
}
