package artifactsvc

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/artifactpreview/pdfsheet"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools/artifact"
)

const (
	pdfWidthInline   = 720
	pdfWidthFull     = 1200
	pdfPagesInline   = 1
	pdfPagesFull     = 4
	pdfPagesMax      = 8
	sheetRowsInline  = 10
	sheetRowsFull    = 100
	sheetRowsMax     = 1000
	sheetColumnLimit = 80
)

// previewPDF renders the requested pages to PNG objects. Page is 1-based; the
// reply carries the page count so the viewer can walk the rest.
func (s *Service) previewPDF(ctx context.Context, rc artifact.Receipt, req seam.ArtifactsPreviewRequest) (*payload, bool, error) {
	first := max(req.Page, 1)
	count, width := req.PageLimit, pdfWidthFull
	if req.Mode == seam.ArtifactPreviewInline {
		width = pdfWidthInline
		if count <= 0 {
			count = pdfPagesInline
		}
	} else if count <= 0 {
		count = pdfPagesFull
	}
	count = min(count, pdfPagesMax)
	// Renderer startup is once per process and has its own runaway guard, so
	// the per-preview deadline below measures the render alone and a startup
	// failure never enters the failure cache. The startup reports itself once
	// (pdfsheet), so a waiter's failure is not noted as another outage. The
	// wait is part of this request's reply budget: it never outlasts it, and
	// a startup still running when the budget ends answers "still starting".
	wait := s.eng.startupWait
	if until, ok := ctx.Deadline(); ok {
		wait = min(wait, time.Until(until))
	}
	if err := pdfsheet.WaitPDFRenderer(ctx, wait); err != nil {
		if budgetSpent(ctx) {
			return nil, false, newPreviewError("ERR-PREVIEW-PDF-STARTING", friendly("ERR-PREVIEW-PDF-STARTING"),
				fmt.Errorf("PDF renderer still starting when this request's %s reply budget ran out", s.eng.replyBudget))
		}
		return nil, false, asPreviewError(err)
	}
	params := fmt.Sprintf("p%d,n%d,w%d", first, count, width)
	return s.cachedPreview(ctx, rc, "pdf", params, func(ctx context.Context) (result, error) {
		data, err := s.readSource(ctx, rc, engineInputMax)
		if err != nil {
			return result{}, err
		}
		out := &payload{Kind: seam.ArtifactPreviewPDF, FirstPage: first, Pages: []string{}}
		size := 0
		for i := 0; i < count; i++ {
			png, pages, err := pdfsheet.RenderPDFPage(ctx, data, first-1+i, width)
			if pages > 0 {
				out.PageCount = pages
			}
			if err != nil {
				if i > 0 && pdfsheet.IsCode(err, "ERR-PREVIEW-PDF-PAGE") {
					break // ran past the last page: return the pages we have
				}
				return result{}, err
			}
			ref, err := s.Store.Objects.Put(ctx, png, "image/png")
			if err != nil {
				return result{}, newPreviewError(CodeStore, "A rendered page could not be saved.", err)
			}
			out.Pages = append(out.Pages, s.Store.Objects.URI(ref))
			size += len(png)
		}
		return result{payload: out, size: 512 + size/64 + len(out.Pages)*128}, nil
	})
}

// previewSheet returns one window of one sheet as strings, with the workbook's
// sheet list and spreadsheet column letters. Rows start at row_offset.
func (s *Service) previewSheet(ctx context.Context, rc artifact.Receipt, req seam.ArtifactsPreviewRequest) (*payload, bool, error) {
	rows := req.RowLimit
	if rows <= 0 {
		rows = sheetRowsFull
		if req.Mode == seam.ArtifactPreviewInline {
			rows = sheetRowsInline
		}
	}
	rows = min(rows, sheetRowsMax)
	offset := max(req.RowOffset, 0)
	filename := sheetFilename(rc)
	params := fmt.Sprintf("s%s,o%d,n%d", req.Sheet, offset, rows)
	return s.cachedPreview(ctx, rc, "spreadsheet", params, func(ctx context.Context) (result, error) {
		data, err := s.readSource(ctx, rc, engineInputMax)
		if err != nil {
			return result{}, err
		}
		g, err := pdfsheet.Spreadsheet(ctx, data, filename, pdfsheet.Options{Sheet: req.Sheet, RowOffset: offset, RowLimit: rows, ColumnLimit: sheetColumnLimit})
		if err != nil {
			return result{}, err
		}
		out := &payload{Kind: seam.ArtifactPreviewSpreadsheet, Sheet: g.Sheet, RowOffset: g.RowOffset, Rows: g.Rows,
			ColCount: g.ColCount, Columns: columnLetters(g.ColCount), Truncated: g.Truncated, Sheets: make([]seam.ArtifactSheet, 0, len(g.Sheets))}
		size := 256
		for _, sh := range g.Sheets {
			out.Sheets = append(out.Sheets, seam.ArtifactSheet{Name: sh.Name, TotalRows: sh.TotalRows, TotalCols: sh.TotalCols})
		}
		for _, row := range g.Rows {
			for _, cell := range row {
				size += len(cell) + 16
			}
		}
		return result{payload: out, size: size}, nil
	})
}

// sheetFilename gives the engine a name whose extension picks the parser. The
// recorded filename wins; otherwise the media type does.
func sheetFilename(rc artifact.Receipt) string {
	switch extOf(rc.Filename) {
	case ".csv", ".tsv", ".xlsx", ".xlsm", ".xls", ".ods":
		return rc.Filename
	}
	ext := map[string]string{
		"text/csv": ".csv", "text/tab-separated-values": ".tsv", "application/vnd.ms-excel": ".xls",
		"application/vnd.oasis.opendocument.spreadsheet":                    ".ods",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet": ".xlsx",
		"application/vnd.ms-excel.sheet.macroEnabled.12":                    ".xlsm",
	}[rc.MediaType]
	return "sheet" + ext
}

// columnLetters returns A, B, ..., Z, AA, AB, ... for n columns.
func columnLetters(n int) []string {
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		var b []byte
		for c := i; c >= 0; c = c/26 - 1 {
			b = append([]byte{byte('A' + c%26)}, b...)
		}
		out = append(out, string(b))
	}
	return out
}
