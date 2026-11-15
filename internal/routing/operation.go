package routing

import "context"

// SetOperationCapture installs the host's single configuration capture. A bound
// view owns its inventory, vendor order and local endpoint for Resolve + Decide.
func (p *Pools) SetOperationCapture(capture func(context.Context) (*Pools, error)) {
	p.capture = capture
}
func (p *Pools) Bind(ctx context.Context) (*Pools, error) {
	if p.capture == nil {
		return p, nil
	}
	return p.capture(ctx)
}

func (p *Pools) SetVendorOrderReader(read func(context.Context) (VendorOrder, error)) {
	p.readVendorOrder = read
}
func (p *Pools) ReadVendorOrder(ctx context.Context) (VendorOrder, error) {
	if p.readVendorOrder != nil {
		return p.readVendorOrder(ctx)
	}
	return p.auto.vendorOrder(ctx), nil
}
