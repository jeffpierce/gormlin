package ollama

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const streamLimit = 64 << 20
const recordLimit = 8 << 20

type wireResponse struct {
	Model       string          `json:"model"`
	Message     wireMessage     `json:"message"`
	Done        *bool           `json:"done"`
	DoneReason  json.RawMessage `json:"done_reason"`
	Error       string          `json:"error"`
	RemoteHost  string          `json:"remote_host"`
	RemoteModel string          `json:"remote_model"`
}
type decoder struct {
	req         seam.DispatchRequest
	sink        seam.StreamSink
	sequence    int64
	out         seam.DispatchOutcome
	facts       map[string]int64
	ids         map[seam.OpaqueID]bool
	local       bool
	observation *streamObservation
	assistant   seam.Content
	pendingKind seam.ContentBlockType
	pendingText strings.Builder
	reasoning   reasoningFilter
	// textTools is set when tools travel in the text protocol (text_tools.go).
	textTools *textToolFilter
}

func (a *Adapter) decode(ctx context.Context, body io.Reader, req seam.DispatchRequest, sink seam.StreamSink, observe bool, textTools *textToolFilter) (seam.DispatchOutcome, map[string]int64, *streamObservation, error) {
	d := decoder{req: req, sink: sink, facts: map[string]int64{}, ids: map[seam.OpaqueID]bool{}, local: a.local, textTools: textTools}
	if observe {
		d.observation = newStreamObservation()
	}
	if err := d.emit(seam.StreamMessageStarted, nil, nil); err != nil {
		return d.out, d.facts, d.observation, err
	}
	var err error
	if req.Command.Stream {
		limited := &io.LimitedReader{R: body, N: streamLimit + 1}
		scanner := bufio.NewScanner(limited)
		scanner.Buffer(make([]byte, 64<<10), recordLimit)
		for scanner.Scan() {
			if ctx.Err() != nil {
				err = ctx.Err()
				break
			}
			if limited.N <= 0 {
				err = responseFail("stream_size_exceeded")
				break
			}
			if len(strings.TrimSpace(scanner.Text())) == 0 {
				continue
			}
			if err = d.chunk(scanner.Bytes()); err != nil {
				break
			}
			if d.out.TerminalEventType != "" {
				return d.out, d.facts, d.observation, nil
			}
		}
		if err == nil && scanner.Err() != nil {
			err = streamFail("stream_read_failed")
		}
	} else {
		var raw []byte
		raw, err = io.ReadAll(io.LimitReader(body, recordLimit+1))
		if err != nil {
			err = streamFail("response_read_failed")
		} else if len(raw) > recordLimit {
			err = responseFail("response_size_exceeded")
		} else {
			err = d.chunk(raw)
		}
	}
	if ctx.Err() != nil {
		err = ctx.Err()
		d.out.StopReason = seam.StopReasonCancelled
		if errors.Is(err, context.Canceled) {
			d.out.AssistantContent = d.stoppedText()
		}
	} else {
		err = d.finishResponseFailure(err)
	}
	if err == nil && d.out.TerminalEventType == "" {
		// The connection ended before Ollama's done frame: the outcome is
		// genuinely unknown, so this stays the uncertain path.
		err = streamFail("stream_terminal_lost")
	}
	return d.out, d.facts, d.observation, err
}

// streamFail names a read that ended without Ollama's final frame. The request
// was sent; whether Ollama finished it is unknown.
func streamFail(reason string) error { return &Error{Reason: reason, Transport: true} }

func (d *decoder) chunk(raw []byte) error {
	var r wireResponse
	if json.Unmarshal(raw, &r) != nil {
		return responseFail("invalid_response_json")
	}
	doneReason, doneReasonPresent, doneReasonKind, reasonErr := decodeDoneReason(r.DoneReason)
	if reasonErr != nil {
		return responseFail("invalid_response_json")
	}
	if d.observation != nil && r.Done != nil && *r.Done {
		d.observation.observeDoneReason(doneReason, doneReasonPresent, doneReasonKind)
	}
	if r.Error != "" {
		failure := streamError(r.Error)
		if err := d.emit(seam.StreamMessageFailed, nil, nil); err != nil {
			return errors.Join(failure, err)
		}
		d.out.TerminalEventType, d.out.StopReason = seam.StreamMessageFailed, seam.StopReasonError
		return failure
	}
	if r.Done == nil {
		return responseFail("response_done_field_missing")
	}
	if d.local && (r.RemoteHost != "" || r.RemoteModel != "") {
		return responseFail("unexpected_remote_inference")
	}
	if r.Message.Role != "" && r.Message.Role != "assistant" {
		return responseFail("unexpected_response_role")
	}
	if len(r.Message.Images) > 0 || r.Message.ToolName != "" || r.Message.ToolCallID != "" {
		return responseFail("unsupported_response_message")
	}
	if err := d.readUsage(raw); err != nil {
		return err
	}
	if r.Message.Thinking != "" {
		if d.observation != nil {
			d.observation.reasoningReceivedBytes += len(r.Message.Thinking)
		}
		if err := d.emitReasoning(d.reasoning.push(r.Message.Thinking)); err != nil {
			return err
		}
	}
	if r.Message.Content != "" || len(r.Message.ToolCalls) > 0 || *r.Done {
		if err := d.emitReasoning(d.reasoning.finish()); err != nil {
			return err
		}
	}
	if r.Message.Content != "" {
		if d.observation != nil {
			d.observation.addText(r.Message.Content)
		}
		if err := d.emitContent(r.Message.Content); err != nil {
			return err
		}
	}
	for _, wire := range r.Message.ToolCalls {
		if err := d.nativeToolCall(wire); err != nil {
			return err
		}
	}
	if !*r.Done {
		return nil
	}
	if err := d.finishTextTools(); err != nil {
		return err
	}
	switch doneReason {
	case "stop", "":
		d.out.StopReason = seam.StopReasonEndTurn
	case "length":
		d.out.StopReason = seam.StopReasonMaxTokens
	case "tool_calls":
		// MiniMax (on the Ollama cloud relay) ends a frame that carries tool
		// calls with the OpenAI-style "tool_calls" instead of "stop". The
		// calls themselves usually arrive on an earlier frame of the same
		// turn, so the check is on the whole turn, not this frame. Claiming
		// tool calls with none received is refused rather than completed as
		// an empty success.
		if len(d.out.ToolCalls) == 0 {
			return toolCallsDoneWithoutCalls(doneReason, doneReasonKind)
		}
		d.out.StopReason = seam.StopReasonToolUse
	default:
		return unsupportedDoneReason(doneReason, doneReasonKind)
	}
	if len(d.out.ToolCalls) > 0 {
		if d.out.StopReason == seam.StopReasonMaxTokens {
			return responseFail("truncated_tool_turn")
		}
		d.out.StopReason = seam.StopReasonToolUse
	}
	if err := d.emit(seam.StreamMessageCompleted, nil, nil); err != nil {
		return err
	}
	d.out.TerminalEventType = seam.StreamMessageCompleted
	d.flushText()
	d.out.AssistantContent = &d.assistant
	return nil
}

// emitReasoning publishes already-filtered reasoning and records it.
func (d *decoder) emitReasoning(text string) error {
	if d.observation != nil {
		d.observation.setReasoningMarkers(d.reasoning.opens, d.reasoning.closes, d.reasoning.kinds())
	}
	if text == "" {
		return nil
	}
	if d.observation != nil {
		d.observation.addReasoning(text)
	}
	c := seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockReasoning, Text: text}}}
	return d.emit(seam.StreamReasoningDelta, &c, nil)
}

func (d *decoder) emit(kind seam.StreamEventType, content *seam.Content, item *string) error {
	ev := seam.StreamEvent{Envelope: d.req.Command.Envelope, StreamID: d.req.StreamID, Sequence: d.sequence, EventType: kind, MessageID: d.req.Command.MessageID, Delta: content, ProviderItemID: item, Terminal: kind.Terminal()}
	ev.SchemaVersion = seam.SchemaStreamEvent
	ev.CreatedAt = time.Now().UTC()
	ev.Redaction = seam.StandardRedaction()
	ev.Causal.EmittedBy = "provider.ollama"
	ev.Causal.MessageID = ev.MessageID
	stream, seq := ev.StreamID, ev.Sequence
	ev.Causal.StreamID = &stream
	ev.Causal.Sequence = &seq
	if err := d.sink.Emit(ev); err != nil {
		return err
	}
	if content != nil {
		for _, block := range content.Blocks {
			if block.Type == seam.ContentBlockText || block.Type == seam.ContentBlockReasoning {
				if d.pendingKind != block.Type {
					d.flushText()
					d.pendingKind = block.Type
				}
				d.pendingText.WriteString(block.Text)
			} else {
				d.flushText()
				d.assistant.Blocks = append(d.assistant.Blocks, block)
			}
		}
	}
	d.sequence++
	return nil
}

func (d *decoder) flushText() {
	if d.pendingText.Len() > 0 {
		d.assistant.Blocks = append(d.assistant.Blocks, seam.ContentBlock{Type: d.pendingKind, Text: d.pendingText.String()})
	}
	d.pendingText.Reset()
	d.pendingKind = ""
}

// stoppedText is the canonical content of a reply that Stop cut off: the text
// the operator already saw, in order, so the next request replays it as the
// assistant turn. Reasoning and tool calls are left out.
func (d *decoder) stoppedText() *seam.Content {
	d.flushText()
	content := &seam.Content{}
	for _, b := range d.assistant.Blocks {
		if b.Type == seam.ContentBlockText && b.Text != "" {
			content.Blocks = append(content.Blocks, b)
		}
	}
	if len(content.Blocks) == 0 {
		return nil
	}
	return content
}
