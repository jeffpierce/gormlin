package palace

import "context"

// forkBudget bounds temporary graph, terminal sets and retained receipts along
// with the source snapshot. A nil budget is the unbounded pure value API.
type forkBudget struct {
	entries         int
	bytes           int64
	retainedEntries int
	retainedBytes   int64
}

func (b *forkBudget) retain(entries int, bytes int64) error {
	if err := b.take(entries, bytes); err != nil {
		return err
	}
	if b != nil {
		b.retainedEntries += entries
		b.retainedBytes += bytes
	}
	return nil
}

func (b *forkBudget) take(entries int, bytes int64) error {
	if b == nil {
		return nil
	}
	if entries < 0 || bytes < 0 || entries > b.entries || bytes > b.bytes {
		return projectionUnavailable("The Palace authority fork projection exceeds its retention bound.", CauseProjectionBoundExceeded)
	}
	b.entries -= entries
	b.bytes -= bytes
	return nil
}

type forkGraph struct {
	index      map[NodeRef]int
	nodes      []NodeRef
	out, in    [][]int
	candidates map[int]bool
	budget     *forkBudget
}

func (g *forkGraph) node(ref NodeRef) (int, error) {
	if id, ok := g.index[ref]; ok {
		return id, nil
	}
	// Includes map/slice spare capacity and SCC traversal bookkeeping. Strings
	// remain referenced from the already-accounted immutable claim snapshot.
	if err := g.budget.take(1, 512); err != nil {
		return 0, err
	}
	id := len(g.nodes)
	g.index[ref] = id
	g.nodes = append(g.nodes, ref)
	g.out = append(g.out, nil)
	g.in = append(g.in, nil)
	return id, nil
}

func projectSupersessionForks(ctx context.Context, edges []ClassedSemanticEdge, budget *forkBudget) ([]AuthorityReceipt, int, error) {
	g := forkGraph{index: map[NodeRef]int{}, candidates: map[int]bool{}, budget: budget}
	for _, edge := range edges {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		if !authorityClaimActive(edge, RelationSupersedes) {
			continue
		}
		older, err := g.node(edge.To)
		if err != nil {
			return nil, 0, err
		}
		newer, err := g.node(edge.From)
		if err != nil {
			return nil, 0, err
		}
		// Charge both adjacency directions, capacity overhead, and condensed
		// graph bookkeeping before appending this edge.
		if err := budget.take(1, 96); err != nil {
			return nil, 0, err
		}
		g.out[older] = append(g.out[older], newer)
		g.in[newer] = append(g.in[newer], older)
		g.candidates[older] = true
	}
	component, members, cyclic, err := g.components(ctx)
	if err != nil {
		return nil, 0, err
	}
	sets, cycles, err := g.terminalSets(ctx, component, members, cyclic)
	if err != nil {
		return nil, 0, err
	}
	var receipts []AuthorityReceipt
	for id := range g.candidates {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		heads := sets[component[id]]
		if len(heads) < 2 {
			continue
		}
		if err := budget.retain(1+len(heads), 256+int64(len(heads))*160); err != nil {
			return nil, 0, err
		}
		nodes := make([]NodeRef, 0, len(heads))
		for head := range heads {
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
			nodes = append(nodes, g.nodes[head])
		}
		if err := sortForkValues(ctx, nodes, budget, 160, func(node NodeRef) string { return node.String() }); err != nil {
			return nil, 0, err
		}
		receipts = append(receipts, presentSortedForkHeads(g.nodes[id], nodes))
	}
	if err := sortForkValues(ctx, receipts, budget, 256, func(receipt AuthorityReceipt) string { return receipt.Subject.String() }); err != nil {
		return nil, 0, err
	}
	return receipts, cycles, nil
}
