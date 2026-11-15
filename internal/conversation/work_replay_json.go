package conversation

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

type replayJSONSpan struct{ start, end int64 }

// replayJSON validates one JSON value incrementally, retaining offsets only
// for requested object keys. Large unrelated strings are never materialized.
type replayJSON struct {
	r     *bufio.Reader
	pos   int64
	depth int
	ctx   context.Context
}

func (p *replayJSON) take() (byte, error) {
	if p.ctx != nil && p.pos&65535 == 0 {
		if err := p.ctx.Err(); err != nil {
			return 0, err
		}
	}
	b, err := p.r.ReadByte()
	if err == nil {
		p.pos++
	}
	return b, err
}

func (p *replayJSON) peek() (byte, error) {
	b, err := p.r.Peek(1)
	if err != nil {
		return 0, err
	}
	return b[0], nil
}

func (p *replayJSON) space() {
	for {
		b, err := p.peek()
		if err != nil || (b != ' ' && b != '\t' && b != '\r') {
			return
		}
		_, _ = p.take()
	}
}

func (p *replayJSON) value(fields map[string]replayJSONSpan) error {
	p.space()
	b, err := p.peek()
	if err != nil {
		return err
	}
	switch b {
	case '{':
		return p.object(fields)
	case '[':
		return p.array()
	case '"':
		_, err = p.string(false)
		return err
	case 't':
		return p.literal("true")
	case 'f':
		return p.literal("false")
	case 'n':
		return p.literal("null")
	default:
		return p.number()
	}
}

func (p *replayJSON) object(fields map[string]replayJSONSpan) error {
	if err := p.enter(); err != nil {
		return err
	}
	defer func() { p.depth-- }()
	_, _ = p.take()
	p.space()
	if p.consume('}') {
		return nil
	}
	for {
		key, err := p.string(fields != nil)
		if err != nil {
			return err
		}
		p.space()
		if !p.consume(':') {
			return fmt.Errorf("expected object colon")
		}
		p.space()
		start := p.pos
		if err = p.value(nil); err != nil {
			return err
		}
		if fields != nil && key != "" {
			for wanted := range fields {
				if strings.EqualFold(wanted, key) {
					if fields[wanted].end > fields[wanted].start {
						return fmt.Errorf("duplicate relevant JSON field %q", wanted)
					}
					fields[wanted] = replayJSONSpan{start, p.pos}
					break
				}
			}
		}
		p.space()
		if p.consume('}') {
			return nil
		}
		if !p.consume(',') {
			return fmt.Errorf("expected object comma")
		}
		p.space()
	}
}

func (p *replayJSON) array() error {
	if err := p.enter(); err != nil {
		return err
	}
	defer func() { p.depth-- }()
	_, _ = p.take()
	p.space()
	if p.consume(']') {
		return nil
	}
	for {
		if err := p.value(nil); err != nil {
			return err
		}
		p.space()
		if p.consume(']') {
			return nil
		}
		if !p.consume(',') {
			return fmt.Errorf("expected array comma")
		}
	}
}

func (p *replayJSON) enter() error {
	p.depth++
	if p.depth > 10000 {
		return fmt.Errorf("JSON nesting exceeds decoder limit")
	}
	return nil
}

func (p *replayJSON) consume(want byte) bool {
	b, err := p.peek()
	if err != nil || b != want {
		return false
	}
	_, _ = p.take()
	return true
}

func (p *replayJSON) literal(value string) error {
	for i := range value {
		b, err := p.take()
		if err != nil || b != value[i] {
			return fmt.Errorf("invalid JSON literal")
		}
	}
	return nil
}

// replayJSONFields parses a single bounded section with the same grammar.
func replayJSONFields(ctx context.Context, reader io.Reader, names ...string) (map[string]replayJSONSpan, error) {
	fields := make(map[string]replayJSONSpan, len(names))
	for _, name := range names {
		fields[name] = replayJSONSpan{}
	}
	p := replayJSON{r: bufio.NewReaderSize(reader, 64<<10), ctx: ctx}
	if err := p.value(fields); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	p.space()
	if _, err := p.peek(); err != io.EOF {
		return nil, fmt.Errorf("unexpected data after JSON value")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return fields, nil
}

func decodeReplayKey(raw []byte) (string, error) {
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", err
	}
	return value, nil
}
