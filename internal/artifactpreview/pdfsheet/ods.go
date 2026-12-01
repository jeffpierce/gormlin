package pdfsheet

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"
)

func odsGrid(ctx context.Context, data []byte, opt Options) (Grid, error) {
	z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil {
		return Grid{}, typed("ERR-PREVIEW-ZIP", e)
	}
	var content []byte
	for _, f := range z.File {
		if f.Name == "content.xml" {
			r, e := f.Open()
			if e != nil {
				return Grid{}, e
			}
			content, e = readBounded(r, maxZipExpanded)
			r.Close()
			if e != nil {
				return Grid{}, typed("ERR-PREVIEW-LIMIT", e)
			}
			break
		}
	}
	if content == nil {
		return Grid{}, typed("ERR-PREVIEW-ODS", fmt.Errorf("content.xml missing"))
	}
	return parseODS(ctx, content, opt)
}

func parseODS(ctx context.Context, data []byte, opt Options) (Grid, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	g := Grid{}
	var current *Sheet
	var row []string
	var cell strings.Builder
	var cellValue string
	var cellRepeat, rowRepeat, col int
	inRow, inCell, inPara := false, false, false
	work := 0
	totalCells := 0
	for {
		if work%1024 == 0 {
			if e := ctx.Err(); e != nil {
				return Grid{}, typed("ERR-PREVIEW-CANCELLED", e)
			}
		}
		tok, e := d.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return Grid{}, typed("ERR-PREVIEW-ODS-XML", e)
		}
		work++
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "table":
				name := attr(t, "name")
				g.Sheets = append(g.Sheets, Sheet{Name: name})
				current = &g.Sheets[len(g.Sheets)-1]
				inRow = false
			case "table-row":
				if current != nil {
					inRow = true
					row = nil
					col = 0
					rowRepeat = repeat(t, "number-rows-repeated")
				}
			case "table-cell", "covered-table-cell":
				if inRow {
					inCell = true
					inPara = false
					cell.Reset()
					cellValue = attr(t, "value")
					if cellValue == "" {
						cellValue = attr(t, "date-value")
					}
					if cellValue == "" {
						cellValue = attr(t, "boolean-value")
					}
					cellRepeat = repeat(t, "number-columns-repeated")
				}
			case "p":
				if inCell {
					inPara = true
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "p":
				inPara = false
			case "table-cell", "covered-table-cell":
				if inCell {
					v := cellValue
					if cell.Len() > 0 {
						v = cell.String()
					}
					for n := 0; n < cellRepeat && col < maxCells; n++ {
						if col < opt.ColumnLimit {
							row = append(row, v)
						}
						col++
					}
					inCell = false
					if col >= maxCells {
						return Grid{}, typed("ERR-PREVIEW-LIMIT", fmt.Errorf("cell limit %d", maxCells))
					}
				}
			case "table-row":
				if inRow && current != nil {
					if current.TotalRows+rowRepeat > maxCells {
						return Grid{}, typed("ERR-PREVIEW-LIMIT", fmt.Errorf("row limit %d", maxCells))
					}
					current.TotalCols = max(current.TotalCols, col)
					totalCells += col * rowRepeat
					if totalCells > maxCells {
						return Grid{}, typed("ERR-PREVIEW-LIMIT", fmt.Errorf("workbook cell limit %d", maxCells))
					}
					for n := 0; n < rowRepeat; n++ {
						ri := current.TotalRows
						if current.Name == opt.Sheet || opt.Sheet == "" && len(g.Sheets) == 1 {
							if ri >= opt.RowOffset && len(g.Rows) < opt.RowLimit {
								out := make([]string, min(col, opt.ColumnLimit))
								copy(out, row)
								g.Rows = append(g.Rows, out)
							}
						}
						current.TotalRows++
					}
					inRow = false
				}
			case "table":
				current = nil
			}
		case xml.CharData:
			if inPara && inCell {
				cell.Write([]byte(t))
				if cell.Len() > 1<<20 {
					return Grid{}, typed("ERR-PREVIEW-LIMIT", fmt.Errorf("cell text exceeds limit"))
				}
			}
		}
	}
	if len(g.Sheets) == 0 {
		return Grid{}, typed("ERR-PREVIEW-ODS", fmt.Errorf("no sheets found"))
	}
	selected := opt.Sheet
	if selected == "" {
		selected = g.Sheets[0].Name
	}
	idx := -1
	for i, s := range g.Sheets {
		if s.Name == selected {
			idx = i
			break
		}
	}
	if idx < 0 {
		return Grid{}, typed("ERR-PREVIEW-SHEET", fmt.Errorf("sheet %q not found", selected))
	}
	// Rows are collected for the default first sheet while parsing; non-first sheet selection is parsed by a second bounded pass.
	if idx != 0 {
		g.Rows = nil
		if e := collectODSSheet(ctx, data, opt, selected, &g); e != nil {
			return Grid{}, e
		}
	}
	s := g.Sheets[idx]
	g.Sheet = selected
	g.RowOffset = opt.RowOffset
	g.ColCount = min(s.TotalCols, opt.ColumnLimit)
	g.Truncated = s.TotalRows > opt.RowOffset+len(g.Rows) || s.TotalCols > opt.ColumnLimit
	return g, nil
}

func collectODSSheet(ctx context.Context, data []byte, opt Options, name string, g *Grid) error {
	// Reuse the token parser with a selection parameter by extracting the target sheet's rows.
	d := xml.NewDecoder(bytes.NewReader(data))
	inTable, inRow, inCell, inPara := false, false, false, false
	tableName := ""
	row := []string{}
	var text strings.Builder
	var val string
	rr, cr, col := 1, 1, 0
	index := 0
	for {
		if e := ctx.Err(); e != nil {
			return typed("ERR-PREVIEW-CANCELLED", e)
		}
		tok, e := d.Token()
		if e == io.EOF {
			return nil
		}
		if e != nil {
			return typed("ERR-PREVIEW-ODS-XML", e)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "table":
				inTable = true
				tableName = attr(t, "name")
			case "table-row":
				if inTable && tableName == name {
					inRow = true
					row = nil
					col = 0
					rr = repeat(t, "number-rows-repeated")
				}
			case "table-cell", "covered-table-cell":
				if inRow {
					inCell = true
					text.Reset()
					val = attr(t, "value")
					if val == "" {
						val = attr(t, "date-value")
					}
					if val == "" {
						val = attr(t, "boolean-value")
					}
					cr = repeat(t, "number-columns-repeated")
				}
			case "p":
				inPara = inCell
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "p":
				inPara = false
			case "table-cell", "covered-table-cell":
				if inCell {
					if text.Len() > 0 {
						val = text.String()
					}
					for n := 0; n < cr && col < maxCells; n++ {
						if col < opt.ColumnLimit {
							row = append(row, val)
						}
						col++
					}
					inCell = false
				}
			case "table-row":
				if inRow {
					for n := 0; n < rr; n++ {
						if index >= opt.RowOffset && len(g.Rows) < opt.RowLimit {
							out := make([]string, min(col, opt.ColumnLimit))
							copy(out, row)
							g.Rows = append(g.Rows, out)
						}
						index++
					}
					inRow = false
				}
			case "table":
				inTable = false
			}
		case xml.CharData:
			if inPara && inCell {
				text.Write([]byte(t))
				if text.Len() > 1<<20 {
					return typed("ERR-PREVIEW-LIMIT", fmt.Errorf("cell text exceeds limit"))
				}
			}
		}
	}
}

func attr(t xml.StartElement, name string) string {
	for _, a := range t.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}
func repeat(t xml.StartElement, name string) int {
	n, e := strconv.Atoi(attr(t, name))
	if e != nil || n < 1 {
		return 1
	}
	if n > maxCells {
		return maxCells
	}
	return n
}
