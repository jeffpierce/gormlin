package pdfsheet

import (
	"errors"
	"fmt"
)

type Error struct {
	Code  string
	Cause error
}

func (e *Error) Error() string {
	if e.Cause == nil {
		return e.Code
	}
	return e.Code + ": " + e.Cause.Error()
}
func (e *Error) Unwrap() error           { return e.Cause }
func typed(code string, err error) error { return &Error{Code: code, Cause: err} }
func IsCode(err error, code string) bool { var e *Error; return errors.As(err, &e) && e.Code == code }

var ErrUnsupported = errors.New("unsupported spreadsheet format")

func unsupported(ext string) error {
	return typed("ERR-PREVIEW-UNSUPPORTED", fmt.Errorf("%w: %s", ErrUnsupported, ext))
}

type Sheet struct {
	Name      string `json:"name"`
	TotalRows int    `json:"total_rows"`
	TotalCols int    `json:"total_cols"`
}
type Grid struct {
	Sheets    []Sheet    `json:"sheets"`
	Sheet     string     `json:"sheet"`
	RowOffset int        `json:"row_offset"`
	Rows      [][]string `json:"rows"`
	ColCount  int        `json:"col_count"`
	Truncated bool       `json:"truncated"`
}
type Options struct {
	Sheet                            string
	RowOffset, RowLimit, ColumnLimit int
}
