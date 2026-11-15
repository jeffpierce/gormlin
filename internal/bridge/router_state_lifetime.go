package bridge

// Materialize through the same Once as StateChanges: publication racing final
// close can only receive this permanently stopped sink, never a new worker.
func (r *Router) stopStateChanges() {
	r.StateChanges()
	r.state.Stop()
}

func (r *Router) closeStateChanges() {
	r.stopStateChanges()
	r.state.Close()
}
