package palace

import "context"

type forkFrame struct{ node, next int }

// components uses iterative Kosaraju traversal so malformed long chains do not
// consume the Go call stack. Each component represents mutually reachable
// supersession nodes; a closed cycle has no invented terminal head.
func (g *forkGraph) components(ctx context.Context) ([]int, [][]int, []bool, error) {
	seen := make([]bool, len(g.nodes))
	order := make([]int, 0, len(g.nodes))
	for start := range g.nodes {
		if seen[start] {
			continue
		}
		seen[start] = true
		stack := []forkFrame{{node: start}}
		for len(stack) > 0 {
			if err := ctx.Err(); err != nil {
				return nil, nil, nil, err
			}
			top := &stack[len(stack)-1]
			if top.next == len(g.out[top.node]) {
				order = append(order, top.node)
				stack = stack[:len(stack)-1]
				continue
			}
			next := g.out[top.node][top.next]
			top.next++
			if !seen[next] {
				seen[next] = true
				stack = append(stack, forkFrame{node: next})
			}
		}
	}
	component := make([]int, len(g.nodes))
	for i := range component {
		component[i] = -1
	}
	var members [][]int
	for i := len(order) - 1; i >= 0; i-- {
		start := order[i]
		if component[start] >= 0 {
			continue
		}
		id := len(members)
		members = append(members, nil)
		component[start] = id
		stack := []int{start}
		for len(stack) > 0 {
			if err := ctx.Err(); err != nil {
				return nil, nil, nil, err
			}
			node := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			members[id] = append(members[id], node)
			for _, next := range g.in[node] {
				if err := ctx.Err(); err != nil {
					return nil, nil, nil, err
				}
				if component[next] < 0 {
					component[next] = id
					stack = append(stack, next)
				}
			}
		}
	}
	cyclic := make([]bool, len(members))
	for id, nodes := range members {
		cyclic[id] = len(nodes) > 1
	}
	for node, nexts := range g.out {
		if err := ctx.Err(); err != nil {
			return nil, nil, nil, err
		}
		for _, next := range nexts {
			if err := ctx.Err(); err != nil {
				return nil, nil, nil, err
			}
			if node == next {
				cyclic[component[node]] = true
			}
		}
	}
	return component, members, cyclic, nil
}

// terminalSets unions terminal nodes backwards through the component DAG.
// Duplicate claims and convergent paths therefore yield only one head.
func (g *forkGraph) terminalSets(ctx context.Context, component []int, members [][]int, cyclic []bool) ([]map[int]struct{}, int, error) {
	remaining := make([]int, len(members))
	parents := make([][]int, len(members))
	sets := make([]map[int]struct{}, len(members))
	cycles := 0
	for _, yes := range cyclic {
		if yes {
			cycles++
		}
	}
	for node, nexts := range g.out {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		for _, next := range nexts {
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
			from, to := component[node], component[next]
			if from == to {
				continue
			}
			remaining[from]++
			parents[to] = append(parents[to], from)
		}
	}
	var queue []int
	for id := range members {
		if remaining[id] != 0 {
			continue
		}
		if !cyclic[id] {
			if err := g.budget.take(1, 128); err != nil {
				return nil, 0, err
			}
			sets[id] = map[int]struct{}{members[id][0]: {}}
		}
		queue = append(queue, id)
	}
	for pos := 0; pos < len(queue); pos++ {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		child := queue[pos]
		for _, parent := range parents[child] {
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
			for head := range sets[child] {
				if err := ctx.Err(); err != nil {
					return nil, 0, err
				}
				if _, exists := sets[parent][head]; exists {
					continue
				}
				if err := g.budget.take(1, 128); err != nil {
					return nil, 0, err
				}
				if sets[parent] == nil {
					sets[parent] = make(map[int]struct{})
				}
				sets[parent][head] = struct{}{}
			}
			remaining[parent]--
			if remaining[parent] == 0 {
				queue = append(queue, parent)
			}
		}
	}
	return sets, cycles, nil
}
