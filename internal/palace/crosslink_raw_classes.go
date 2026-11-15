package palace

// rememberRawClasses pairs the adopted effective rows with the stored rows in
// their original order. Nil source slots were omitted by the adoption walk.
// Only inferred differences need saving; an explicit crosslink mutation adopts
// the effective values while unrelated catalog writes serialize the originals.
func (c *crosslinkState) rememberRawClasses(stored []*CrossDBEdge) {
	index := 0
	for _, raw := range stored {
		if raw == nil {
			continue
		}
		effective := c.edges[index]
		index++
		if raw.Class == effective.Class {
			continue
		}
		if c.rawClasses == nil {
			c.rawClasses = make(map[*CrossDBEdge]EdgeClass)
		}
		c.rawClasses[effective] = raw.Class
	}
}

// crosslinkCatalogFields is the stored view, which may differ in class from
// the effective read view until an explicit crosslink mutation commits.
func (c *crosslinkState) crosslinkCatalogFields() ([]*CrossDBEdge, int64, uint64) {
	if c == nil {
		empty := newCrosslinkState()
		return empty.edges, empty.nextID, empty.revision
	}
	if len(c.rawClasses) == 0 {
		return c.edges, c.nextID, c.revision
	}
	rows := make([]*CrossDBEdge, 0, len(c.edges))
	for _, edge := range c.edges {
		if class, ok := c.rawClasses[edge]; ok {
			copy := *edge
			copy.Class = class
			rows = append(rows, &copy)
		} else {
			rows = append(rows, edge)
		}
	}
	return rows, c.nextID, c.revision
}
