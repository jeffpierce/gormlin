package pdfsheet

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"
	"unicode/utf16"

	"golang.org/x/text/encoding/charmap"
)

func delimited(ctx context.Context, data []byte, opt Options, preferred rune) (Grid, error) {
	text, e := decodeText(data)
	if e != nil {
		return Grid{}, e
	}
	sep := sniffDelimiter(text, preferred)
	reader := csv.NewReader(strings.NewReader(text))
	reader.Comma = sep
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = false
	name := "Sheet1"
	var rows [][]string
	count, cols := 0, 0
	for {
		if count%128 == 0 {
			if e := ctx.Err(); e != nil {
				return Grid{}, typed("ERR-PREVIEW-CANCELLED", e)
			}
		}
		record, e := reader.Read()
		if e == io.EOF {
			break
		}
		if e != nil {
			return Grid{}, typed("ERR-PREVIEW-CSV", e)
		}
		if count >= maxCells {
			return Grid{}, typed("ERR-PREVIEW-LIMIT", fmt.Errorf("row scan limit %d", maxCells))
		}
		cols = max(cols, len(record))
		if count >= opt.RowOffset && len(rows) < opt.RowLimit {
			r := make([]string, min(len(record), opt.ColumnLimit))
			copy(r, record[:len(r)])
			rows = append(rows, r)
		}
		count++
	}
	return Grid{Sheets: []Sheet{{Name: name, TotalRows: count, TotalCols: cols}}, Sheet: name, RowOffset: opt.RowOffset, Rows: rows, ColCount: min(cols, opt.ColumnLimit), Truncated: count > opt.RowOffset+len(rows) || cols > opt.ColumnLimit}, nil
}

func decodeText(b []byte) (string, error) {
	switch {
	case bytes.HasPrefix(b, []byte{0xef, 0xbb, 0xbf}):
		return string(b[3:]), nil
	case bytes.HasPrefix(b, []byte{0xff, 0xfe}):
		if len(b[2:])%2 != 0 {
			return "", fmt.Errorf("odd UTF-16LE byte count")
		}
		u := make([]uint16, (len(b)-2)/2)
		for i := range u {
			u[i] = uint16(b[2+i*2]) | uint16(b[3+i*2])<<8
		}
		return string(utf16.Decode(u)), nil
	case bytes.HasPrefix(b, []byte{0xfe, 0xff}):
		if len(b[2:])%2 != 0 {
			return "", fmt.Errorf("odd UTF-16BE byte count")
		}
		u := make([]uint16, (len(b)-2)/2)
		for i := range u {
			u[i] = uint16(b[2+i*2])<<8 | uint16(b[3+i*2])
		}
		return string(utf16.Decode(u)), nil
	}
	if bytes.ToValidUTF8(b, nil) != nil && !bytes.Equal(bytes.ToValidUTF8(b, nil), b) {
		decoded, e := charmap.Windows1252.NewDecoder().Bytes(b)
		if e != nil {
			return "", e
		}
		return string(decoded), nil
	}
	return string(b), nil
}

func sniffDelimiter(text string, fallback rune) rune {
	sample := text
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	best := fallback
	score := -1
	for _, sep := range []rune{',', '\t', ';', '|'} {
		r := csv.NewReader(strings.NewReader(sample))
		r.Comma = sep
		r.FieldsPerRecord = -1
		r.LazyQuotes = true
		counts := map[int]int{}
		for n := 0; n < 12; n++ {
			row, e := r.Read()
			if e != nil {
				break
			}
			if len(row) > 1 {
				counts[len(row)]++
			}
		}
		for fields, n := range counts {
			v := fields * n
			if v > score {
				score = v
				best = sep
			}
		}
	}
	return best
}

func slogDebug(ctx context.Context, msg string, size int, d time.Duration, truncated bool) {
	slog.DebugContext(ctx, msg, "module", "artifactpreview", "input_bytes", size, "elapsed_ms", d.Milliseconds(), "truncated", truncated)
}
