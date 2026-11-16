package mcpclient

import (
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// serverOffers is what one session's server offers besides tools: the
// instructions it gave when it connected, and the prompts, resources and
// resource templates it lists when it declares those capabilities. It lives
// and dies with its session (one generation), so a reconnect replaces it and a
// removed or disabled server takes it away. The lists are refreshed when the
// server says they changed, the same way the tool catalog is.
type serverOffers struct {
	instructions    string
	instructionsSum string
	prompts         *mcp.PromptCapabilities
	resources       *mcp.ResourceCapabilities

	mu           sync.Mutex
	promptList   []seam.MCPPrompt
	resourceList []seam.MCPResource
	templateList []seam.MCPResourceTemplate
	// An epoch counts the server's change notices for a list; an attempt is
	// the epoch its last refresh began from. A list is stale while they differ
	// or while its last refresh failed (cause).
	promptEpoch, promptAttempt     uint64
	resourceEpoch, resourceAttempt uint64
	promptCause, resourceCause     string
	instructionPages               int
	served                         servedTexts
}

func newServerOffers(state *mcp.InitializeResult) *serverOffers {
	o := &serverOffers{served: servedTexts{items: map[string]*servedText{}}}
	if state == nil {
		return o
	}
	o.instructions = state.Instructions
	if o.instructions != "" {
		o.instructionsSum = textSum(o.instructions)
	}
	if caps := state.Capabilities; caps != nil {
		o.prompts, o.resources = caps.Prompts, caps.Resources
	}
	return o
}

// changed records a server's list-changed notice for prompts or resources.
func (o *serverOffers) changed(kind string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	switch kind {
	case "prompts":
		o.promptEpoch++
	case "resources":
		o.resourceEpoch++
	}
}

// dirty reports a change notice no refresh has begun from yet.
func (o *serverOffers) dirty() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.promptEpoch != o.promptAttempt || o.resourceEpoch != o.resourceAttempt
}

func (o *serverOffers) promptsStale() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.promptCause != "" || o.promptEpoch != o.promptAttempt
}

func (o *serverOffers) resourcesStale() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.resourceCause != "" || o.resourceEpoch != o.resourceAttempt
}

// project adds what the server offers to its Admin and status row.
func (o *serverOffers) project(state *seam.MCPServerState) {
	o.mu.Lock()
	defer o.mu.Unlock()
	state.InstructionsBytes = len(o.instructions)
	state.OffersPrompts, state.PromptCount = o.prompts != nil, len(o.promptList)
	state.OffersResources = o.resources != nil
	state.ResourceCount, state.ResourceTemplateCount = len(o.resourceList), len(o.templateList)
}

func (o *serverOffers) countInstructionPage() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.instructionPages++
	return o.instructionPages
}

// servedTexts keeps the rendered text of the prompts and resources read in
// this session, so the later pages of one read come from the same text the
// first page did, and counts the pages served of each. It is bounded by entry
// count and bytes; the least recently used entry goes first.
type servedTexts struct {
	items map[string]*servedText
	bytes int
	clock uint64
}

type servedText struct {
	text, sum, mime string
	parts           []seam.MCPContentPart
	pages           int
	used            uint64
}

// A text over maxServedBytes is not kept: each of its later pages asks the
// server again.
const (
	maxServedTexts = 16
	maxServedBytes = 32 << 20
)

func (o *serverOffers) servedText(key string) (servedText, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	item, ok := o.served.items[key]
	if !ok {
		return servedText{}, false
	}
	o.served.clock++
	item.used = o.served.clock
	return *item, true
}

// keep stores a freshly read text; its page count carries on from an earlier
// read of the same item. Parts are kept without their bytes.
func (o *serverOffers) keep(key string, fresh servedText) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if old, ok := o.served.items[key]; ok {
		fresh.pages = old.pages
		o.served.bytes -= len(old.text)
		delete(o.served.items, key)
	}
	fresh.parts = withoutData(fresh.parts)
	if len(fresh.text) > maxServedBytes {
		return
	}
	for len(o.served.items) > 0 && (len(o.served.items) >= maxServedTexts || o.served.bytes+len(fresh.text) > maxServedBytes) {
		o.evictOldest()
	}
	o.served.clock++
	fresh.used = o.served.clock
	o.served.items[key] = &fresh
	o.served.bytes += len(fresh.text)
}

func (o *serverOffers) evictOldest() {
	oldest := ""
	for key, item := range o.served.items {
		if oldest == "" || item.used < o.served.items[oldest].used {
			oldest = key
		}
	}
	if oldest == "" {
		return
	}
	o.served.bytes -= len(o.served.items[oldest].text)
	delete(o.served.items, oldest)
}

// countPage adds one served page to an item and returns its total so far.
func (o *serverOffers) countPage(key string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	if item, ok := o.served.items[key]; ok {
		item.pages++
		return item.pages
	}
	return 1
}

func withoutData(parts []seam.MCPContentPart) []seam.MCPContentPart {
	out := make([]seam.MCPContentPart, len(parts))
	for i, part := range parts {
		part.Data = nil
		out[i] = part
	}
	return out
}
