package office

import (
	"context"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
)

type node struct {
	Name    string
	Attr    map[string]string
	Text    string
	Kids    []node
	Content []nodeContent
}

type nodeContent struct {
	text  string
	child *node
}

func (n *node) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	n.Name = start.Name.Local
	n.Attr = make(map[string]string, len(start.Attr))
	for _, a := range start.Attr {
		n.Attr[a.Name.Space+"|"+a.Name.Local] = a.Value
		if a.Name.Space == "" {
			n.Attr[a.Name.Local] = a.Value
		} else if _, exists := n.Attr[a.Name.Local]; !exists {
			n.Attr[a.Name.Local] = a.Value
		}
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
			copy := c
			n.Content = append(n.Content, nodeContent{child: &copy})
		case xml.CharData:
			text := string(v)
			n.Text += text
			n.Content = append(n.Content, nodeContent{text: text})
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
func (n node) attrNS(local, namespacePart string) string {
	for key, value := range n.Attr {
		if strings.HasSuffix(key, "|"+local) && strings.Contains(strings.ToLower(key), strings.ToLower(namespacePart)) {
			return value
		}
	}
	return ""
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
	var b strings.Builder
	var walk func(node)
	walk = func(cur node) {
		if len(cur.Content) == 0 {
			b.WriteString(cur.Text)
			for _, c := range cur.Kids {
				walk(c)
			}
			return
		}
		for _, part := range cur.Content {
			if part.child != nil {
				walk(*part.child)
			} else {
				b.WriteString(part.text)
			}
		}
	}
	walk(n)
	return b.String()
}

func nodeTextContext(ctx context.Context, n node) (string, error) {
	var b strings.Builder
	visited := 0
	var walk func(node) error
	walk = func(cur node) error {
		visited++
		if visited&127 == 0 {
			if err := checkDocumentContext(ctx); err != nil {
				return err
			}
		}
		if len(cur.Content) == 0 {
			b.WriteString(cur.Text)
			for _, c := range cur.Kids {
				if err := walk(c); err != nil {
					return err
				}
			}
			return nil
		}
		for _, part := range cur.Content {
			if part.child != nil {
				if err := walk(*part.child); err != nil {
					return err
				}
			} else {
				b.WriteString(part.text)
			}
		}
		return nil
	}
	if err := walk(n); err != nil {
		return "", err
	}
	return b.String(), nil
}
