package codex

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// codexFrameBytes is the largest turn/start params the managed transport
// accepts.
const codexFrameBytes = appserver.MaxRequestParamsBytes

// importBudget bounds a history import into a fresh Codex thread. The native
// thread could not be resumed, so the saved transcript becomes one data
// packet; without a budget it can outgrow both the model window and the
// managed transport frame and then refuse every send.
type importBudget struct {
	windowTokens     int64
	windowSource     string
	historyTokens    int
	maxHistoryImages int
	maxImageBytes    int
	maxToolTextBytes int
}

const (
	defaultCodexWindowTokens = 258400 // 272k at Codex's 95% effective window
	importWindowShare        = 2      // history may use up to 1/2 of the window
	imageTokenEstimate       = 1100   // a <=2048px image at high detail
	bytesPerToken            = 4
)

func newImportBudget(windowTokens int64, source string) importBudget {
	if windowTokens <= 0 {
		windowTokens = defaultCodexWindowTokens
		if source == "" {
			source = "default"
		}
	}
	return importBudget{windowTokens: windowTokens, windowSource: source,
		historyTokens: int(windowTokens / importWindowShare), maxHistoryImages: 6,
		maxImageBytes: 3 << 20, maxToolTextBytes: 16 << 10}
}

// contextImportReport is the observable account of what an import sent.
type contextImportReport struct {
	Entries, KeptEntries, OmittedEntries int
	ImagesKept, ImagesOmitted            int
	ToolOutputsTrimmed                   int
	EstimatedTokens, BudgetTokens        int
	WindowTokens                         int64
	WindowSource                         string
	ImagesReencoded                      int
	RequestBytes                         int
	// FirstEntryPinned is true when the conversation's first exchange was kept
	// although exchanges after it were left out.
	FirstEntryPinned bool
}

func (r contextImportReport) bounded() bool {
	return r.OmittedEntries > 0 || r.ImagesOmitted > 0 || r.ToolOutputsTrimmed > 0
}

// newestKept is how many of the kept exchanges are the newest ones.
func (r contextImportReport) newestKept() int {
	if r.FirstEntryPinned {
		return r.KeptEntries - 1
	}
	return r.KeptEntries
}

// pinnedShare caps the pinned first exchange at a quarter of the budget, so
// one huge opening paste cannot crowd out the recent conversation.
const pinnedShare = 4

// boundHistory trims tool output, keeps only the newest historical images,
// and drops whole exchanges until the estimate fits the budget. The newest
// exchange is always kept, and so is the first one (it usually states the
// task) when it fits a quarter of the budget. Counts are taken from what is
// actually sent, and the packet gets a note the model can read.
func boundHistory(packet *contextPacket, budget importBudget) contextImportReport {
	report := contextImportReport{BudgetTokens: budget.historyTokens, WindowTokens: budget.windowTokens, WindowSource: budget.windowSource}
	messages := packet.HistoricalMessages
	totalImages := 0
	for i := range messages {
		report.ToolOutputsTrimmed += capToolText(messages[i].Content, budget.maxToolTextBytes, 0)
		walkImages(messages[i].Content, 0, func(*seam.ContentBlock) { totalImages++ })
	}
	keptImages, imageBytes := 0, 0
	for i := len(messages) - 1; i >= 0; i-- {
		walkImages(messages[i].Content, 0, func(block *seam.ContentBlock) {
			if keptImages < budget.maxHistoryImages && imageBytes+int(block.Size) <= budget.maxImageBytes {
				keptImages++
				imageBytes += int(block.Size)
				return
			}
			*block = seam.ContentBlock{Type: seam.ContentBlockText, Text: "[image omitted from imported history: " +
				block.MediaType + ", " + strconv.FormatInt(block.Size/1024, 10) + " KB. Ask the user to attach it again if it matters.]"}
		})
	}
	report.Entries = countEntries(messages)
	kept, pinned := cutHistory(messages, budget.historyTokens)
	report.FirstEntryPinned = pinned
	for i := range kept {
		report.EstimatedTokens += contentTokens(kept[i].Content, 0)
		walkImages(kept[i].Content, 0, func(*seam.ContentBlock) { report.ImagesKept++ })
	}
	report.ImagesOmitted = totalImages - report.ImagesKept
	report.KeptEntries = countEntries(kept)
	report.OmittedEntries = report.Entries - report.KeptEntries
	packet.HistoricalMessages = kept
	if report.bounded() {
		packet.HistoryNote = historyNote(report)
	}
	return report
}

// cutHistory keeps the newest exchanges that fit tokens, plus the first
// exchange when it fits a quarter of the budget. It decides per whole
// exchange, so an exchange is never split; only the newest exchange (always
// kept) can by itself exceed the budget.
func cutHistory(messages []contextMessage, tokens int) ([]contextMessage, bool) {
	if len(messages) == 0 {
		return messages, false
	}
	pin, used := entryEnd(messages, 0), 0
	for i := 0; i < pin; i++ {
		used += contentTokens(messages[i].Content, 0)
	}
	if pin == len(messages) || used > tokens/pinnedShare {
		pin, used = 0, 0
	}
	cut := len(messages)
	for cut > pin {
		start, cost := cut-1, 0
		for start > pin && messages[start-1].entry == messages[cut-1].entry {
			start--
		}
		for i := start; i < cut; i++ {
			cost += contentTokens(messages[i].Content, 0)
		}
		if cut < len(messages) && used+cost > tokens {
			break
		}
		used += cost
		cut = start
	}
	if pin == 0 {
		return messages[cut:], false
	}
	if cut == pin {
		return messages, false // everything fit; nothing in between was dropped
	}
	kept := make([]contextMessage, 0, pin+len(messages)-cut)
	kept = append(append(kept, messages[:pin]...), messages[cut:]...)
	return kept, true
}

// entryEnd is the index just past the exchange that starts at from.
func entryEnd(messages []contextMessage, from int) int {
	end := from
	for end < len(messages) && messages[end].entry == messages[from].entry {
		end++
	}
	return end
}

func countEntries(messages []contextMessage) int {
	seen := map[int]bool{}
	for _, message := range messages {
		seen[message.entry] = true
	}
	return len(seen)
}

func historyNote(r contextImportReport) string {
	included := fmt.Sprintf("the newest %d of %d saved exchanges", r.newestKept(), r.Entries)
	if r.FirstEntryPinned {
		included = "the conversation's first exchange and " + included
	}
	return "Gormlin could not resume the earlier Codex thread, so this packet carries saved history. It includes " + included +
		"; " + r.leftOut() + " were left out to fit the model window. Ask the user if you need something from earlier in the conversation."
}

// leftOut names only what was actually left out, e.g. "6 exchanges in
// between and 7 images".
func (r contextImportReport) leftOut() string {
	parts := []string{}
	if r.OmittedEntries > 0 {
		where := "older"
		if r.FirstEntryPinned {
			where = "in between"
		}
		parts = append(parts, fmt.Sprintf("%d exchanges %s", r.OmittedEntries, where))
	}
	if r.ImagesOmitted > 0 {
		parts = append(parts, fmt.Sprintf("%d images", r.ImagesOmitted))
	}
	if r.ToolOutputsTrimmed > 0 {
		parts = append(parts, fmt.Sprintf("the middle of %d long tool outputs", r.ToolOutputsTrimmed))
	}
	switch len(parts) {
	case 0:
		return "nothing"
	case 1:
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

func capToolText(content *seam.Content, limit, depth int) int {
	if content == nil || depth > 16 {
		return 0
	}
	trimmed := 0
	for i := range content.Blocks {
		block := &content.Blocks[i]
		if block.ToolResult == nil {
			continue
		}
		result := *block.ToolResult
		result.Content = cloneContextContent(result.Content)
		for j := range result.Content.Blocks {
			inner := &result.Content.Blocks[j]
			if inner.Type == seam.ContentBlockText {
				if text, cut := headTail(inner.Text, limit); cut {
					inner.Text = text
					trimmed++
				}
			}
		}
		trimmed += capToolText(&result.Content, limit, depth+1)
		block.ToolResult = &result
	}
	return trimmed
}

func walkImages(content *seam.Content, depth int, visit func(*seam.ContentBlock)) {
	if content == nil || depth > 16 {
		return
	}
	for i := len(content.Blocks) - 1; i >= 0; i-- {
		block := &content.Blocks[i]
		if block.Type == seam.ContentBlockImage && !block.GeneratedWithoutObject() {
			visit(block)
		}
		if block.ToolResult != nil {
			result := *block.ToolResult
			result.Content = cloneContextContent(result.Content)
			walkImages(&result.Content, depth+1, visit)
			block.ToolResult = &result
		}
	}
}

func contentTokens(content *seam.Content, depth int) int {
	if content == nil || depth > 16 {
		return 0
	}
	tokens := 0
	for _, block := range content.Blocks {
		switch {
		case block.Type == seam.ContentBlockImage:
			tokens += imageTokenEstimate
		case block.ToolCall != nil:
			tokens += (len(block.ToolCall.Name) + len(block.ToolCall.Arguments)) / bytesPerToken
		case block.ToolResult != nil:
			tokens += contentTokens(&block.ToolResult.Content, depth+1)
		default:
			tokens += len(block.Text) / bytesPerToken
		}
	}
	return tokens + 8
}
