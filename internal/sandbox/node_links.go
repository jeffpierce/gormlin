package sandbox

import _ "embed"

// nodeLinks lets npm workspaces, npm link and pnpm work where Windows refuses
// junctions, as it does in every app container.
//
//go:embed node_links.cjs
var nodeLinks []byte
