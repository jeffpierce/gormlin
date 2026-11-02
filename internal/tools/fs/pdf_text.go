package fs

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/ledongthuc/pdf"
)

// errPDFNoText means the PDF opened but no page carries extractable text,
// which is what a scanned PDF looks like.
var errPDFNoText = errors.New("the PDF has no extractable text")

// parsePageRange reads a 1-based "N" or "N-M" selector against pageCount.
func parsePageRange(selector string, pageCount int) (first, last int, err error) {
	selector = strings.TrimSpace(selector)
	if selector == "" {
		return 1, pageCount, nil
	}
	from, to, isRange := strings.Cut(selector, "-")
	if first, err = strconv.Atoi(strings.TrimSpace(from)); err != nil {
		return 0, 0, fmt.Errorf("pages %q is not N or N-M", selector)
	}
	last = first
	if isRange {
		if last, err = strconv.Atoi(strings.TrimSpace(to)); err != nil {
			return 0, 0, fmt.Errorf("pages %q is not N or N-M", selector)
		}
	}
	if first < 1 || last < first || last > pageCount {
		return 0, 0, fmt.Errorf("pages %q is outside this PDF's %d pages", selector, pageCount)
	}
	return first, last, nil
}

// readPDFText extracts the text of the selected pages, each under a
// "--- page N of M ---" line so offset/limit paging and the model can both
// name a page. The PDF library panics on malformed input; that is returned as
// an error naming the page it failed on.
func readPDFText(data []byte, pages string) (text string, total int, err error) {
	var page int
	defer func() {
		if r := recover(); r != nil {
			text, err = "", fmt.Errorf("the PDF is malformed (page %d: %v)", page, r)
		}
	}()
	reader, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		if errors.Is(err, pdf.ErrInvalidPassword) {
			return "", 0, errors.New("the PDF is password protected")
		}
		return "", 0, fmt.Errorf("the PDF could not be opened: %w", err)
	}
	total = reader.NumPage()
	first, last, err := parsePageRange(pages, total)
	if err != nil {
		return "", total, err
	}
	var out strings.Builder
	extracted := false
	for page = first; page <= last; page++ {
		pageText, err := reader.Page(page).GetPlainText(nil)
		if err != nil {
			return "", total, fmt.Errorf("page %d could not be read: %w", page, err)
		}
		if strings.TrimSpace(pageText) != "" {
			extracted = true
		}
		fmt.Fprintf(&out, "--- page %d of %d ---\n%s\n", page, total, strings.TrimSpace(pageText))
	}
	if !extracted {
		return "", total, errPDFNoText
	}
	return out.String(), total, nil
}

func pagesParam(params map[string]any) (string, error) {
	raw, supplied := params["pages"]
	if !supplied {
		return "", nil
	}
	value, ok := raw.(string)
	if !ok {
		return "", newToolError(CodePath, `the "pages" parameter must be a string such as "3" or "2-5"`, nil)
	}
	return value, nil
}

// pdfRefusal says why no text came back and what to do about it.
func pdfRefusal(path string, cause error) string {
	if errors.Is(cause, errPDFNoText) {
		return fmt.Sprintf("The PDF %q has no extractable text; it is probably scanned pages. Attach it to the conversation if this model can read PDFs or images.", path)
	}
	return fmt.Sprintf("The PDF %q could not be read as text: %v.", path, cause)
}
