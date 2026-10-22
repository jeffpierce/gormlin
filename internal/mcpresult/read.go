package mcpresult

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/untrustedcontent"
)

func (m Mapper) Read(ctx context.Context, request seam.ToolResultReadRequest) (seam.ToolResultReadReply, error) {
	ref := objects.Ref{Digest: request.Artifact.SHA256, Size: request.Artifact.Size, MediaType: request.Artifact.MediaType}
	if request.Artifact.URI == "" || m.Objects.URI(ref) != request.Artifact.URI {
		return seam.ToolResultReadReply{}, errors.New("result reference does not match its immutable digest")
	}
	if request.OffsetBytes < 0 || request.MaxBytes < 0 || request.MaxBytes > inlineBytes {
		return seam.ToolResultReadReply{}, errors.New("result range requires a nonnegative offset and at most 262144 bytes")
	}
	data, err := m.Objects.Read(ctx, ref)
	if err != nil {
		return seam.ToolResultReadReply{}, err
	}
	if !utf8.Valid(data) {
		return seam.ToolResultReadReply{}, errors.New("this result artifact contains binary data; use its attachment link")
	}
	start := request.OffsetBytes
	if start > int64(len(data)) {
		return seam.ToolResultReadReply{}, errors.New("result offset is past the retained content")
	}
	for start > 0 && start < int64(len(data)) && !utf8.RuneStart(data[start]) {
		start--
	}
	limit := request.MaxBytes
	if limit == 0 {
		limit = 64 << 10
	}
	end := min(start+int64(limit), int64(len(data)))
	for end > start && end < int64(len(data)) && !utf8.RuneStart(data[end]) {
		end--
	}
	if end == start && start < int64(len(data)) {
		return seam.ToolResultReadReply{}, errors.New("result range is smaller than its next UTF-8 character")
	}
	content := strings.Clone(string(data[start:end]))
	frame, err := untrustedcontent.Text("mcp.read_result", content)
	if err != nil {
		return seam.ToolResultReadReply{}, err
	}
	execution := tools.ExecutionContextFrom(ctx)
	untrustedcontent.Receipt(ctx, "mcp.result", string(execution.OperationID), "mcp.read_result", "frame", "retained MCP result text is untrusted", frame)
	return seam.ToolResultReadReply{Artifact: request.Artifact, Text: frame.Text,
		OffsetBytes: start, ReturnedBytes: int(end - start), NextOffset: end, Complete: end == int64(len(data)), UntrustedData: true}, nil
}
