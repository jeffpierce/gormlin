package pdfsheet

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	xls "github.com/MeKo-Christian/xls"
	"github.com/xuri/excelize/v2"
)

const (
	maxInput       = 64 << 20
	maxZipExpanded = 128 << 20
	maxZipEntries  = 2048
	maxCells       = 2_000_000
	defaultRows    = 100
	maxWindowRows  = 1000
	defaultCols    = 80
)

// Spreadsheet previews one requested window while reporting workbook dimensions.
func Spreadsheet(ctx context.Context, data []byte, filename string, opt Options) (Grid, error) {
	start := time.Now()
	ext := strings.ToLower(filepath.Ext(filename))
	if len(data) > maxInput {
		return Grid{}, typed("ERR-PREVIEW-LIMIT", fmt.Errorf("input has %d bytes (limit %d)", len(data), maxInput))
	}
	if err := ctx.Err(); err != nil {
		return Grid{}, typed("ERR-PREVIEW-CANCELLED", err)
	}
	if opt.RowOffset < 0 {
		return Grid{}, typed("ERR-PREVIEW-OPTIONS", fmt.Errorf("negative row offset"))
	}
	if opt.RowLimit <= 0 {
		opt.RowLimit = defaultRows
	}
	if opt.RowLimit > maxWindowRows {
		opt.RowLimit = maxWindowRows
	}
	if opt.ColumnLimit <= 0 {
		opt.ColumnLimit = defaultCols
	}
	if opt.ColumnLimit > defaultCols {
		opt.ColumnLimit = defaultCols
	}
	var g Grid
	var err error
	switch ext {
	case ".csv":
		g, err = delimited(ctx, data, opt, ',')
	case ".tsv":
		g, err = delimited(ctx, data, opt, '\t')
	case ".xlsx", ".xlsm":
		if err = checkZip(data); err == nil {
			g, err = xlsxGrid(ctx, data, opt)
		}
	case ".xls":
		g, err = xlsGrid(ctx, data, opt)
	case ".ods":
		if err = checkZip(data); err == nil {
			g, err = odsGrid(ctx, data, opt)
		}
	default:
		err = unsupported(ext)
	}
	if err != nil {
		if _, ok := err.(*Error); ok {
			return Grid{}, err
		}
		return Grid{}, typed("ERR-PREVIEW-DECODE", err)
	}
	slogDebug(ctx, "spreadsheet preview", len(data), time.Since(start), g.Truncated)
	return g, nil
}

func checkZip(data []byte) error {
	r, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil {
		return typed("ERR-PREVIEW-ZIP", e)
	}
	if len(r.File) > maxZipEntries {
		return typed("ERR-PREVIEW-LIMIT", fmt.Errorf("zip has %d entries", len(r.File)))
	}
	var expanded uint64
	for _, f := range r.File {
		if f.Flags&1 != 0 {
			return typed("ERR-PREVIEW-ZIP", fmt.Errorf("encrypted entry %q", f.Name))
		}
		expanded += f.UncompressedSize64
		if expanded > maxZipExpanded {
			return typed("ERR-PREVIEW-LIMIT", fmt.Errorf("zip expands beyond %d bytes", maxZipExpanded))
		}
	}
	return nil
}

func xlsxGrid(ctx context.Context, data []byte, opt Options) (Grid, error) {
	f, e := excelize.OpenReader(bytes.NewReader(data), excelize.Options{UnzipSizeLimit: maxZipExpanded})
	if e != nil {
		return Grid{}, typed("ERR-PREVIEW-XLSX", e)
	}
	defer f.Close()
	names := f.GetSheetList()
	g := Grid{Sheets: make([]Sheet, 0, len(names))}
	selected := opt.Sheet
	if selected == "" && len(names) > 0 {
		selected = names[0]
	}
	found := false
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return Grid{}, typed("ERR-PREVIEW-CANCELLED", err)
		}
		it, e := f.Rows(name)
		if e != nil {
			return Grid{}, e
		}
		s := Sheet{Name: name}
		if dimension, dimErr := f.GetSheetDimension(name); dimErr == nil {
			parts := strings.Split(dimension, ":")
			if col, _, coordErr := excelize.CellNameToCoordinates(parts[len(parts)-1]); coordErr == nil {
				s.TotalCols = col
			}
		}
		if merges, mergeErr := f.GetMergeCells(name, true); mergeErr == nil {
			for _, merge := range merges {
				if col, _, coordErr := excelize.CellNameToCoordinates(merge.GetEndAxis()); coordErr == nil {
					s.TotalCols = max(s.TotalCols, col)
				}
			}
		}
		rowIndex := 0
		cellsScanned := 0
		for it.Next() {
			if rowIndex%128 == 0 {
				if err := ctx.Err(); err != nil {
					it.Close()
					return Grid{}, typed("ERR-PREVIEW-CANCELLED", err)
				}
			}
			if rowIndex >= maxCells {
				return Grid{}, typed("ERR-PREVIEW-LIMIT", fmt.Errorf("workbook cell scan limit %d", maxCells))
			}
			cells, e := it.Columns()
			if e != nil {
				it.Close()
				return Grid{}, e
			}
			cellsScanned += len(cells)
			if cellsScanned > maxCells {
				it.Close()
				return Grid{}, typed("ERR-PREVIEW-LIMIT", fmt.Errorf("workbook cell scan limit %d", maxCells))
			}
			s.TotalRows++
			s.TotalCols = max(s.TotalCols, len(cells))
			if name == selected {
				found = true
				if rowIndex >= opt.RowOffset && len(g.Rows) < opt.RowLimit {
					row := make([]string, min(max(len(cells), s.TotalCols), opt.ColumnLimit))
					for c := range row {
						ref, _ := excelize.CoordinatesToCellName(c+1, rowIndex+1)
						row[c], e = f.GetCellValue(name, ref)
						if e != nil {
							it.Close()
							return Grid{}, e
						}
					}
					g.Rows = append(g.Rows, row)
				}
			}
			rowIndex++
		}
		e = it.Close()
		if e != nil {
			return Grid{}, e
		}
		g.Sheets = append(g.Sheets, s)
	}
	if !found {
		return Grid{}, typed("ERR-PREVIEW-SHEET", fmt.Errorf("sheet %q not found", selected))
	}
	g.Sheet = selected
	g.RowOffset = opt.RowOffset
	for _, s := range g.Sheets {
		if s.Name == selected {
			g.ColCount = min(s.TotalCols, opt.ColumnLimit)
			g.Truncated = s.TotalRows > opt.RowOffset+len(g.Rows) || s.TotalCols > opt.ColumnLimit
			break
		}
	}
	return g, nil
}

func xlsGrid(ctx context.Context, data []byte, opt Options) (Grid, error) {
	wb, e := xls.OpenReader(bytes.NewReader(data))
	if e != nil {
		return Grid{}, typed("ERR-PREVIEW-XLS", e)
	}
	g := Grid{}
	var selected *xls.WorkSheet
	for i := 0; i < wb.NumSheets(); i++ {
		sh := wb.GetSheet(i)
		if sh == nil {
			continue
		}
		s := Sheet{Name: sh.Name, TotalRows: int(sh.MaxRow) + 1}
		cellsScanned := 0
		for r := 0; r <= int(sh.MaxRow); r++ {
			if r%256 == 0 {
				if e := ctx.Err(); e != nil {
					return Grid{}, typed("ERR-PREVIEW-CANCELLED", e)
				}
			}
			row := sh.Row(r)
			if row != nil && row.LastCol()+1 > s.TotalCols {
				s.TotalCols = row.LastCol() + 1
			}
			if row != nil {
				cellsScanned += row.LastCol() + 1
				if cellsScanned > maxCells {
					return Grid{}, typed("ERR-PREVIEW-LIMIT", fmt.Errorf("workbook cell scan limit %d", maxCells))
				}
			}
		}
		g.Sheets = append(g.Sheets, s)
		if (opt.Sheet == "" && selected == nil) || opt.Sheet == sh.Name {
			selected = sh
		}
	}
	if selected == nil {
		return Grid{}, typed("ERR-PREVIEW-SHEET", fmt.Errorf("sheet %q not found", opt.Sheet))
	}
	g.Sheet = selected.Name
	g.RowOffset = opt.RowOffset
	s := g.Sheets[0]
	for _, v := range g.Sheets {
		if v.Name == selected.Name {
			s = v
			break
		}
	}
	end := min(s.TotalRows, opt.RowOffset+opt.RowLimit)
	if int64(end)*int64(max(1, s.TotalCols)) > maxCells {
		return Grid{}, typed("ERR-PREVIEW-LIMIT", fmt.Errorf("cell scan limit %d", maxCells))
	}
	for r := opt.RowOffset; r < end; r++ {
		row := selected.Row(r)
		out := make([]string, min(s.TotalCols, opt.ColumnLimit))
		if row != nil {
			for c := range out {
				out[c] = row.Col(c)
			}
		}
		g.Rows = append(g.Rows, out)
	}
	g.ColCount = min(s.TotalCols, opt.ColumnLimit)
	g.Truncated = end < s.TotalRows || g.ColCount < s.TotalCols
	return g, nil
}

// Limit reads are deliberately explicit; this helper avoids accidentally slurping zip entries.
func readBounded(r io.Reader, limit int64) ([]byte, error) {
	b, e := io.ReadAll(io.LimitReader(r, limit+1))
	if e == nil && int64(len(b)) > limit {
		return nil, fmt.Errorf("entry exceeds %d bytes", limit)
	}
	return b, e
}
