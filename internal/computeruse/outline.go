package computeruse

import (
	"strconv"
	"strings"
)

// The model is shown an inspected window as an outline, one line per element, and names an
// element by its position in that observation: e1 is the first element, e2 the second. The
// platform's own element identifier (on macOS a path and a 64-character digest, about 110
// bytes, repeated as every child's parent) stays in the observation the service holds. One
// inspect of a mail window was 357-446 KB and 155-165 thousand tokens as JSON records.

// ElementRef is the reference the outline prints for the element at index (0-based).
func ElementRef(index int) string { return "e" + strconv.Itoa(index+1) }

// observedElementID returns the platform identifier of the element ref names in elements.
func observedElementID(elements []Element, ref string) (string, bool) {
	if len(ref) < 2 || ref[0] != 'e' {
		return "", false
	}
	n, err := strconv.Atoi(ref[1:])
	if err != nil || n < 1 || n > len(elements) || ElementRef(n-1) != ref {
		return "", false
	}
	return elements[n-1].ID, true
}

// Outline renders elements, in the order the platform returned them, as one line each:
//
//	<one space per nesting level>role "name" [ref] value="..." patterns flags class=... id=... @x,y wxh
//
// Only what an element has is written: no name, value, pattern, flag, class or automation
// identifier is printed empty or at its default. The bounds are omitted for an element with no
// area. A parent appears before its children; an element whose parent is not in the list is at
// the left margin.
func Outline(elements []Element) string {
	depth := make(map[string]int, len(elements))
	var out strings.Builder
	for index, element := range elements {
		level := 0
		if parent, ok := depth[element.ParentID]; ok && element.ParentID != "" {
			level = parent + 1
		}
		depth[element.ID] = level
		for i := 0; i < level; i++ {
			out.WriteByte(' ')
		}
		out.WriteString(element.Role)
		if element.Name != "" {
			out.WriteByte(' ')
			out.WriteString(strconv.Quote(element.Name))
		}
		out.WriteString(" [")
		out.WriteString(ElementRef(index))
		out.WriteByte(']')
		if element.Value != "" && !element.Password {
			out.WriteString(" value=")
			out.WriteString(strconv.Quote(element.Value))
		}
		for _, pattern := range element.Patterns {
			out.WriteByte(' ')
			out.WriteString(pattern)
		}
		writeElementFlags(&out, element)
		if element.ClassName != "" {
			out.WriteString(" class=")
			out.WriteString(element.ClassName)
		}
		if element.AutomationID != "" {
			out.WriteString(" id=")
			out.WriteString(strconv.Quote(element.AutomationID))
		}
		if bounds := element.Bounds; bounds.Width > 0 && bounds.Height > 0 {
			out.WriteString(" @" + strconv.Itoa(bounds.X) + "," + strconv.Itoa(bounds.Y) + " " +
				strconv.Itoa(bounds.Width) + "x" + strconv.Itoa(bounds.Height))
		}
		out.WriteByte('\n')
	}
	return out.String()
}

func writeElementFlags(out *strings.Builder, element Element) {
	if !element.Enabled {
		out.WriteString(" disabled")
	}
	if element.Focused {
		out.WriteString(" focused")
	}
	if element.Offscreen {
		out.WriteString(" offscreen")
	}
	if element.Password {
		out.WriteString(" password")
	}
	if element.Selected != nil && *element.Selected {
		out.WriteString(" selected")
	}
	if element.ToggleState != "" {
		out.WriteString(" toggle=" + element.ToggleState)
	}
	if element.ExpandState != "" {
		out.WriteString(" " + element.ExpandState)
	}
	if element.ReadOnly != nil && !*element.ReadOnly {
		out.WriteString(" editable")
	}
}
