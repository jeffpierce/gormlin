package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// tailDecline says the index cannot answer this read exactly. The caller parses
// the file instead; the reason goes to the log.
type tailDecline string

func (d tailDecline) Error() string { return string(d) }

func declinef(format string, args ...any) error { return tailDecline(fmt.Sprintf(format, args...)) }

// tailReader serves history from a line index: it decodes only the lines of
// the groups it returns. It repeats the committed fold's reading of the
// envelopes (transcript_committed.go resultPair, pairForAssistant) for the
// lines it reaches, and declines whatever those rules cannot settle from them.
type tailReader struct {
	file                         *os.File
	ix                           *lineIndex
	conversationID, transcriptID string
	decoded                      int
	decodedBytes                 int64
}

// line decodes the whole line at a 1-based position, as the file load would.
func (t *tailReader) line(pos int) (transcriptFileLine, error) {
	env := t.ix.env(pos)
	raw := make([]byte, env.size)
	if _, err := t.file.ReadAt(raw, env.off); err != nil {
		return transcriptFileLine{}, declinef("read_line_%d: %v", pos, err)
	}
	line, err := decodeTranscriptLine(raw, pos, t.conversationID, t.transcriptID)
	if err != nil {
		return line, declinef("decode_line_%d: %v", pos, err)
	}
	if line.EntryID != env.entryID {
		return line, declinef("line_%d_changed_under_read", pos)
	}
	t.decoded++
	t.decodedBytes += env.size
	return line, nil
}

type groupKind int

const (
	groupNone     groupKind = iota // a result with no operator row
	groupPair                      // a result that published its message pair
	groupTerminal                  // a result that ended a turn with no pair
)

type groupClass struct {
	kind       groupKind
	user, asst int
	result     transcriptFileLine
	head       Head
}

// classify decodes the result line at pos and says which kind of group it is.
func (t *tailReader) classify(pos int) (groupClass, error) {
	env := t.ix.env(pos)
	line, err := t.line(pos)
	if err != nil {
		return groupClass{}, err
	}
	var r struct {
		commitCoordinates
		Outcome seam.Outcome `json:"outcome"`
	}
	if err := json.Unmarshal(line.Result, &r); err != nil {
		return groupClass{}, declinef("result_decode_line_%d: %v", pos, err)
	}
	if r.ConversationID != "" && r.ConversationID != t.conversationID || r.OperationID != "" && r.OperationID != env.op {
		return groupClass{}, declinef("result_coordinates_line_%d", pos)
	}
	out := groupClass{kind: groupTerminal, result: line}
	if r.Outcome == seam.OutcomeCompleted {
		out.kind = groupNone
	}
	if r.HeadID == "" {
		return out, nil // historical terminal-only observation: it commits nothing
	}
	generation := r.Generation
	if generation != nil && env.gen != 0 && *generation != env.gen {
		return groupClass{}, declinef("result_generation_line_%d", pos)
	}
	if generation == nil && env.gen != 0 {
		g := env.gen
		generation = &g
	}
	assistant := 0
	for _, p := range t.ix.assistants[env.op] {
		if p >= pos {
			break
		}
		if generation != nil && t.ix.env(p).gen != *generation {
			continue
		}
		if assistant != 0 {
			return groupClass{}, declinef("ambiguous_assistant_line_%d", pos)
		}
		assistant = p
	}
	if assistant == 0 {
		return out, nil
	}
	user, err := t.pairUser(pos, assistant)
	if err != nil {
		return groupClass{}, err
	}
	if r.MessageID != "" && r.MessageID != t.ix.env(user).messageID {
		return groupClass{}, declinef("result_names_other_message_line_%d", pos)
	}
	a := t.ix.env(assistant)
	return groupClass{kind: groupPair, user: user, asst: assistant, result: line,
		head: makeHead(t.conversationID, r.HeadID, a.gen, a.messageID, line.At)}, nil
}

// pairUser is pairForAssistant over the envelopes before the result at pos.
func (t *tailReader) pairUser(pos, assistant int) (int, error) {
	a := t.ix.env(assistant)
	candidates := t.ix.users[a.gen]
	exact := false
	for _, p := range candidates {
		exact = exact || p < pos && t.ix.env(p).op == a.op
	}
	user := 0
	for _, p := range candidates {
		op := t.ix.env(p).op
		if p >= pos || op != a.op && op != "" || exact && op != a.op {
			continue
		}
		if user != 0 {
			return 0, declinef("ambiguous_user_line_%d", pos)
		}
		user = p
	}
	if user == 0 {
		return 0, declinef("no_user_message_line_%d", pos)
	}
	return user, nil
}

// load decodes the bodies of a classified group.
func (t *tailReader) load(pos int, c groupClass, snapshotLine int) (historyGroup, error) {
	group := historyGroup{line: c.result, position: pos}
	if c.kind == groupPair {
		for i, p := range [2]int{c.user, c.asst} {
			line, err := t.line(p)
			if err != nil {
				return group, err
			}
			group.pair[i] = line
		}
		// Only a partial's terminal frame reads the result body back.
		if outcome := group.pair[1].Message.Outcome; outcome == "" || outcome == seam.OutcomeCompleted {
			group.line.Result = nil
		}
		return group, nil
	}
	if p := t.ix.admission[t.ix.env(pos).op]; p > 0 && p <= snapshotLine {
		admission, err := t.line(p)
		if err != nil {
			return group, err
		}
		group.admission = admission
	}
	return group, nil
}

type tailPage struct {
	groups     []historyGroup // oldest first
	nextBefore int            // the line an older page starts before; 0 when nothing is older
	head       Head
	haveHead   bool
}

// walk takes groups newest first from line `from`: the same ones, in the same
// order, as selectHistoryGroups. It stops at limit groups or at budget bytes of
// message lines (always keeping one), and looks one group further to say
// whether an older page exists. needHead keeps going until a committed head is
// found, for the first page's coordinate. Without lookahead it stops at the page.
func (t *tailReader) walk(ctx context.Context, from, snapshotLine, limit int, budget int64, needHead, lookahead bool) (tailPage, error) {
	var page tailPage
	var raw int64
	stop, past := from, 0
	for pos := from; pos >= 1; pos-- {
		stop = pos
		if t.ix.env(pos).kind != "result" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return page, err
		}
		full := len(page.groups) > 0 && (len(page.groups) >= limit || raw >= budget)
		if full {
			if !lookahead {
				break
			}
			if past++; past > 64 {
				return page, declinef("committed_head_not_near_end")
			}
		}
		class, err := t.classify(pos)
		if err != nil {
			return page, err
		}
		if class.kind == groupPair && !page.haveHead {
			page.head, page.haveHead = class.head, true
		}
		if class.kind == groupNone {
			continue
		}
		if full {
			// A group exists below the page: that is the older cursor.
			page.nextBefore = page.groups[len(page.groups)-1].position
			if page.haveHead || !needHead {
				break
			}
			continue
		}
		group, err := t.load(pos, class, snapshotLine)
		if err != nil {
			return page, err
		}
		page.groups = append(page.groups, group)
		if class.kind == groupPair {
			raw += t.ix.env(class.user).size + t.ix.env(class.asst).size
		}
	}
	if needHead && !page.haveHead {
		return page, declinef("no_committed_head")
	}
	if hp := t.ix.headPublisher; hp != 0 && hp >= stop && hp <= from {
		return page, declinef("head_fact_commit_line_%d", hp)
	}
	reverseGroups(page.groups)
	return page, nil
}

func reverseGroups(groups []historyGroup) {
	for i, j := 0, len(groups)-1; i < j; i, j = i+1, j-1 {
		groups[i], groups[j] = groups[j], groups[i]
	}
}

// logTailDeclined is the cause line for a first page the index could not serve.
func logTailDeclined(conversationID, reason string, took time.Duration) {
	slog.Default().Info("conversation history tail declined", "module", string(seam.ModuleConversation),
		"conversation_id", conversationID, "reason", reason, "index_ms", took.Milliseconds(),
		"effect", "this page is read by parsing the whole transcript")
}
