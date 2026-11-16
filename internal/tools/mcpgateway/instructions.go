package mcpgateway

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// toolsPage is a tool-list page as the model reads it: the first page carries
// the first page of the server's own instructions, in a block of its own that
// names the server and says whose text it is. The tool definition itself
// never changes, so a reconnect that brings new instructions reaches the model
// on its next list, the same way a changed tool list does; generation and
// sha256 tell the two apart.
type toolsPage struct {
	seam.MCPCatalogPage
	ServerInstructions *seam.MCPInstructionsPage `json:"server_instructions,omitempty"`
	// InstructionsError says the server's instructions exist but could not
	// be read for this page.
	InstructionsError string `json:"server_instructions_error,omitempty"`
}

func withInstructions(ctx context.Context, gateway seam.MCPGateway, page seam.MCPCatalogPage) any {
	instructions, err := gateway.Instructions(seam.WithMCPToolList(ctx), page.Server, 0, InstructionsFirstPageBytes)
	var none seam.MCPNotOfferedError
	switch {
	case errors.As(err, &none):
		return page
	case err != nil:
		return toolsPage{MCPCatalogPage: page, InstructionsError: "The server's instructions could not be read: " + err.Error()}
	}
	describeInstructions(&instructions)
	return toolsPage{MCPCatalogPage: page, ServerInstructions: &instructions}
}
