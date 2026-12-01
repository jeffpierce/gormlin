package office

// cloneNode returns a deep copy of n. Parsed layout and master parts are
// cached per archive and shared between slides, so any code that merges
// slide data into an inherited placeholder must work on a clone, never on
// the cached nodes (Kids, Attr and Content are all reference types).
func cloneNode(n node) node {
	out := n
	if n.Attr != nil {
		out.Attr = make(map[string]string, len(n.Attr))
		for key, value := range n.Attr {
			out.Attr[key] = value
		}
	}
	if n.Kids != nil {
		out.Kids = make([]node, len(n.Kids))
		for i := range n.Kids {
			out.Kids[i] = cloneNode(n.Kids[i])
		}
	}
	if n.Content != nil {
		out.Content = make([]nodeContent, len(n.Content))
		for i, part := range n.Content {
			out.Content[i] = nodeContent{text: part.text}
			if part.child != nil {
				child := cloneNode(*part.child)
				out.Content[i].child = &child
			}
		}
	}
	return out
}
