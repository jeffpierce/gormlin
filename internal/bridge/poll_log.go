package bridge

// pollingQuery is the one declaration of the routine reads the page repeats on a timer. Their
// per-request lines log under the poll debug module so an idle window stays quiet. A read leaves
// this list in the same change that moves it to a host push (seam.StateChanged). The list is
// empty: every page read, the review list included, runs once on open and once per push, and
// logs under the bridge module like any other request.
func pollingQuery(Envelope) bool { return false }
