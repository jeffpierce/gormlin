package office

import (
	"encoding/xml"
	"fmt"
	"strconv"
)

type node struct {
	Name string
	Attr map[string]string
	Text string
	Kids []node
}

func (n *node) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	n.Name = start.Name.Local
	n.Attr = make(map[string]string, len(start.Attr))
	for _, a := range start.Attr {
		n.Attr[a.Name.Local] = a.Value
	}
	for {
		t, e := d.Token()
		if e != nil {
			return e
		}
		switch v := t.(type) {
		case xml.StartElement:
			var c node
			if e := d.DecodeElement(&c, &v); e != nil {
				return e
			}
			n.Kids = append(n.Kids, c)
		case xml.CharData:
			n.Text += string(v)
		case xml.EndElement:
			if v.Name.Local == start.Name.Local {
				return nil
			}
		}
	}
}
func (n node) child(name string) node {
	for _, c := range n.Kids {
		if c.Name == name {
			return c
		}
	}
	return node{}
}
func (n node) children(name string) []node {
	out := []node{}
	for _, c := range n.Kids {
		if c.Name == name {
			out = append(out, c)
		}
	}
	return out
}
func (n node) attr(names ...string) string {
	for _, s := range names {
		if v := n.Attr[s]; v != "" {
			return v
		}
	}
	return ""
}
func readNode(data []byte) (node, error) {
	var n node
	if e := tokens(data, func(xml.Token) error { return nil }); e != nil {
		return n, e
	}
	if e := xml.Unmarshal(data, &n); e != nil {
		return n, previewError(ErrXMLInvalid, fmt.Errorf("decode document tree: %w", e))
	}
	return n, nil
}
func atoi(s string) int { n, _ := strconv.Atoi(s); return n }
func nodeText(n node) string {
	out := n.Text
	for _, c := range n.Kids {
		out += nodeText(c)
	}
	return out
}
