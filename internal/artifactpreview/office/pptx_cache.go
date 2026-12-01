package office

import "fmt"

func parsePPTPart(z *archive, part string) (node, error) {
	if z.parsedParts == nil {
		z.parsedParts = make(map[string]node)
	}
	if n, ok := z.parsedParts[part]; ok {
		return n, nil
	}
	data, ok := z.entries[part]
	if !ok {
		return node{}, fmt.Errorf("presentation part %q is missing", part)
	}
	n, err := readNode(data)
	if err == nil {
		z.parsedParts[part] = n
	}
	return n, err
}
