package bridge

import (
	"context"
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaNativeCatalog = "gormlin.conversation.native_catalog.v1"
const SchemaNativeRefresh = "gormlin.conversation.native_refresh.v1"

func init() {
	schemaTable[KindQuery][SchemaNativeCatalog] = struct{}{}
	schemaTable[KindReply][SchemaNativeCatalog] = struct{}{}
	schemaTable[KindCommand][SchemaNativeRefresh] = struct{}{}
	schemaTable[KindReply][SchemaNativeRefresh] = struct{}{}
}

func nativeCatalogRequest(ctx context.Context, env Envelope, deps Deps) (any, error) {
	control, ok := deps.Authority.(seam.NativeCatalogControl)
	if !ok || deps.Endpoint == nil {
		return nil, seam.TypedError{Code: seam.CodeNativeCatalogUnavailable, Message: "Native tool refresh is unavailable."}
	}
	if env.SchemaVersion == SchemaNativeCatalog {
		var q seam.NativeCatalogQuery
		if err := json.Unmarshal(env.Payload, &q); err != nil {
			return nil, seam.TypedError{Code: seam.CodeProtocolUnqualified, Message: "Malformed native catalog query."}
		}
		q.Endpoint = *deps.Endpoint
		return control.InspectNativeCatalog(ctx, q)
	}
	var cmd seam.NativeCatalogCommand
	if err := json.Unmarshal(env.Payload, &cmd); err != nil {
		return nil, seam.TypedError{Code: seam.CodeProtocolUnqualified, Message: "Malformed native refresh command."}
	}
	cmd.Endpoint = *deps.Endpoint
	return control.RefreshNativeCatalog(ctx, cmd)
}
