package conversation

import "fmt"

// Object keys longer than this cannot name one of the bounded schema fields.
const maxReplayKeyBytes = 4096

func (p *replayJSON) string(capture bool) (string, error) {
	if !p.consume('"') {
		return "", fmt.Errorf("expected JSON string")
	}
	var raw []byte
	if capture {
		raw = append(raw, '"')
	}
	keep := func(b byte) {
		if capture && len(raw) <= maxReplayKeyBytes {
			raw = append(raw, b)
		}
	}
	for {
		b, err := p.take()
		if err != nil {
			return "", fmt.Errorf("unterminated JSON string")
		}
		keep(b)
		if b == '"' {
			if capture && len(raw) <= maxReplayKeyBytes {
				return decodeReplayKey(raw)
			}
			return "", nil
		}
		if b < 0x20 {
			return "", fmt.Errorf("control byte in JSON string")
		}
		if b != '\\' {
			continue
		}
		escape, err := p.take()
		if err != nil {
			return "", fmt.Errorf("unterminated JSON escape")
		}
		keep(escape)
		if escape == 'u' {
			for i := 0; i < 4; i++ {
				hex, err := p.take()
				if err != nil || !replayJSONHex(hex) {
					return "", fmt.Errorf("invalid JSON unicode escape")
				}
				keep(hex)
			}
		} else if escape != '"' && escape != '\\' && escape != '/' && escape != 'b' && escape != 'f' && escape != 'n' && escape != 'r' && escape != 't' {
			return "", fmt.Errorf("invalid JSON escape")
		}
	}
}

func replayJSONHex(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'f' || b >= 'A' && b <= 'F'
}

func (p *replayJSON) number() error {
	p.consume('-')
	b, err := p.peek()
	if err != nil {
		return fmt.Errorf("invalid JSON number")
	}
	if b == '0' {
		_, _ = p.take()
	} else if b >= '1' && b <= '9' {
		p.digits()
	} else {
		return fmt.Errorf("invalid JSON number")
	}
	if p.consume('.') && p.digits() == 0 {
		return fmt.Errorf("invalid JSON fraction")
	}
	if p.consume('e') || p.consume('E') {
		if !p.consume('+') {
			p.consume('-')
		}
		if p.digits() == 0 {
			return fmt.Errorf("invalid JSON exponent")
		}
	}
	return nil
}

func (p *replayJSON) digits() int {
	n := 0
	for {
		b, err := p.peek()
		if err != nil || b < '0' || b > '9' {
			return n
		}
		_, _ = p.take()
		n++
	}
}
