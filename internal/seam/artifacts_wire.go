package seam

import "context"

// Wire types for the Artifacts surface: every file an agent makes through the
// artifact tool is listed, read, previewed and opened here. The receipt is the
// arthost contract gormlin.artifact.receipt.v1; previews are derived from the
// stored bytes and never change them. Failures travel inside the reply as a
// typed ArtifactFailure so the page can show the real cause.

const (
	SchemaArtifactsList         = "gormlin.artifacts.list.v1"
	SchemaArtifactsRead         = "gormlin.artifacts.read.v1"
	SchemaArtifactsPreview      = "gormlin.artifacts.preview.v1"
	SchemaArtifactsOpenExternal = "gormlin.artifacts.open_external.v1"
	SchemaArtifactsReveal       = "gormlin.artifacts.reveal.v1"
)

// ArtifactFamily is the closed set of artifact families.
type ArtifactFamily string

const (
	ArtifactFamilyImage        ArtifactFamily = "image"
	ArtifactFamilySVG          ArtifactFamily = "svg"
	ArtifactFamilyHTML         ArtifactFamily = "html"
	ArtifactFamilyMermaid      ArtifactFamily = "mermaid"
	ArtifactFamilyMarkdown     ArtifactFamily = "markdown"
	ArtifactFamilyCode         ArtifactFamily = "code"
	ArtifactFamilyText         ArtifactFamily = "text"
	ArtifactFamilySpreadsheet  ArtifactFamily = "spreadsheet"
	ArtifactFamilyPDF          ArtifactFamily = "pdf"
	ArtifactFamilyDocument     ArtifactFamily = "document"
	ArtifactFamilyPresentation ArtifactFamily = "presentation"
	ArtifactFamilyAudio        ArtifactFamily = "audio"
	ArtifactFamilyVideo        ArtifactFamily = "video"
	ArtifactFamilyArchive      ArtifactFamily = "archive"
	ArtifactFamilyFile         ArtifactFamily = "file"
)

// ArtifactReceipt is gormlin.artifact.receipt.v1 for one version.
type ArtifactReceipt struct {
	Schema       string         `json:"schema"`
	ID           string         `json:"id"`
	Version      int            `json:"version"`
	Title        string         `json:"title"`
	Family       ArtifactFamily `json:"family"`
	MediaType    string         `json:"media_type"`
	Filename     string         `json:"filename"`
	Language     string         `json:"language"`
	Digest       string         `json:"digest"`
	Size         int64          `json:"size"`
	URI          string         `json:"uri"`
	Conversation string         `json:"conversation"`
	AuthorAgent  string         `json:"author_agent"`
	OperationID  string         `json:"operation_id"`
	CreatedAt    string         `json:"created_at"`
}

// ArtifactFailure is the real cause of a refused or failed artifact request.
// Code is the typed ERR-* identifier; Message is for the person; Cause is the
// underlying error text (bounded, never file content).
type ArtifactFailure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Cause   string `json:"cause,omitempty"`
}

// ArtifactsListQuery lists latest versions, newest first. An empty
// ConversationID lists every conversation. Query matches title or filename.
type ArtifactsListQuery struct {
	ConversationID string         `json:"conversation_id,omitempty"`
	Family         ArtifactFamily `json:"family,omitempty"`
	Query          string         `json:"query,omitempty"`
	Cursor         string         `json:"cursor,omitempty"`
	Limit          int            `json:"limit,omitempty"`
}

// ArtifactsListReply is one page. NextCursor is empty on the last page.
type ArtifactsListReply struct {
	OK         bool              `json:"ok"`
	Receipts   []ArtifactReceipt `json:"receipts"`
	NextCursor string            `json:"next_cursor,omitempty"`
	Total      int               `json:"total"`
	Failure    *ArtifactFailure  `json:"failure,omitempty"`
}

// ArtifactsReadQuery names one artifact; the reply holds every version.
type ArtifactsReadQuery struct {
	ID string `json:"id"`
}

type ArtifactsReadReply struct {
	OK       bool              `json:"ok"`
	ID       string            `json:"id"`
	Receipts []ArtifactReceipt `json:"receipts"`
	Failure  *ArtifactFailure  `json:"failure,omitempty"`
}

// ArtifactPreviewMode is the size the page wants: a card in chat or the viewer.
type ArtifactPreviewMode string

const (
	ArtifactPreviewInline ArtifactPreviewMode = "inline"
	ArtifactPreviewFull   ArtifactPreviewMode = "full"
)

// ArtifactPreviewKind says which fields of the reply are filled.
type ArtifactPreviewKind string

const (
	ArtifactPreviewObject       ArtifactPreviewKind = "object"
	ArtifactPreviewText         ArtifactPreviewKind = "text"
	ArtifactPreviewPDF          ArtifactPreviewKind = "pdf"
	ArtifactPreviewSpreadsheet  ArtifactPreviewKind = "spreadsheet"
	ArtifactPreviewDocument     ArtifactPreviewKind = "document"
	ArtifactPreviewPresentation ArtifactPreviewKind = "presentation"
	ArtifactPreviewArchive      ArtifactPreviewKind = "archive"
	ArtifactPreviewFile         ArtifactPreviewKind = "file"
)

// ArtifactsPreviewRequest asks for one derived preview. Version 0 is the
// latest. Page is the 1-based first PDF page and PageLimit how many pages;
// Sheet, RowOffset and RowLimit window a spreadsheet.
type ArtifactsPreviewRequest struct {
	ID        string              `json:"id"`
	Version   int                 `json:"version,omitempty"`
	Mode      ArtifactPreviewMode `json:"mode"`
	Page      int                 `json:"page,omitempty"`
	PageLimit int                 `json:"page_limit,omitempty"`
	Sheet     string              `json:"sheet,omitempty"`
	RowOffset int                 `json:"row_offset,omitempty"`
	RowLimit  int                 `json:"row_limit,omitempty"`
}

type ArtifactSheet struct {
	Name      string `json:"name"`
	TotalRows int    `json:"total_rows"`
	TotalCols int    `json:"total_cols"`
}

type ArtifactArchiveEntry struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// ArtifactsPreviewReply is a typed payload per family; Kind says which group
// of fields is filled. Cached is true when the derived preview came from the
// content-addressed cache.
type ArtifactsPreviewReply struct {
	OK      bool                `json:"ok"`
	Kind    ArtifactPreviewKind `json:"kind"`
	Receipt ArtifactReceipt     `json:"receipt"`
	Cached  bool                `json:"cached"`
	Failure *ArtifactFailure    `json:"failure,omitempty"`
	// object: image, svg, html, mermaid, audio, video.
	URI       string `json:"uri,omitempty"`
	MediaType string `json:"media_type,omitempty"`
	// text: markdown, code, text. Truncated also marks a clipped grid or listing.
	Text      string `json:"text,omitempty"`
	Language  string `json:"language,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	// pdf: page numbers start at FirstPage; Pages are PNG object URIs.
	PageCount int      `json:"page_count,omitempty"`
	FirstPage int      `json:"first_page,omitempty"`
	Pages     []string `json:"pages"`
	// spreadsheet: Columns are the letters A, B, C...; Rows start at RowOffset.
	Sheets    []ArtifactSheet `json:"sheets"`
	Sheet     string          `json:"sheet,omitempty"`
	RowOffset int             `json:"row_offset,omitempty"`
	ColCount  int             `json:"col_count,omitempty"`
	Columns   []string        `json:"columns"`
	Rows      [][]string      `json:"rows"`
	// document: sanitized HTML with its images inlined as data: URIs.
	// presentation: slide SVG object URIs. Fidelity is faithful or approximate.
	HTML     string   `json:"html,omitempty"`
	Fidelity string   `json:"fidelity,omitempty"`
	Notes    []string `json:"notes"`
	Width    float64  `json:"width,omitempty"`
	Height   float64  `json:"height,omitempty"`
	Slides   []string `json:"slides"`
	// archive: entry listing, never extracted to disk.
	Entries      []ArtifactArchiveEntry `json:"entries"`
	TotalEntries int                    `json:"total_entries,omitempty"`
}

// ArtifactsOpenCommand names one version to open or reveal on this computer.
type ArtifactsOpenCommand struct {
	ID      string `json:"id"`
	Version int    `json:"version,omitempty"`
}

// ArtifactsOpenReply says what was done. Path is the file written under the
// app data folder; FileName is its sanitized name.
type ArtifactsOpenReply struct {
	OK       bool             `json:"ok"`
	ID       string           `json:"id"`
	Version  int              `json:"version"`
	FileName string           `json:"file_name,omitempty"`
	Path     string           `json:"path,omitempty"`
	Failure  *ArtifactFailure `json:"failure,omitempty"`
}

// ArtifactService answers the Artifacts surface. open_external and reveal are
// operator actions and exist only on this bridge surface; no agent tool can
// reach them.
type ArtifactService interface {
	List(context.Context, ArtifactsListQuery) ArtifactsListReply
	Read(context.Context, ArtifactsReadQuery) ArtifactsReadReply
	Preview(context.Context, ArtifactsPreviewRequest) ArtifactsPreviewReply
	OpenExternal(context.Context, ArtifactsOpenCommand) ArtifactsOpenReply
	Reveal(context.Context, ArtifactsOpenCommand) ArtifactsOpenReply
}
