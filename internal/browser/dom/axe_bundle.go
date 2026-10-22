package dom

import _ "embed"

// AxeSource is the locally bundled, unmodified axe-core 4.13.0 browser build.
// Its license and third-party notices sit alongside the asset. Only the host
// sends this source through the pinned CEF renderer read channel.
//
//go:embed axe-core-4.13.0.min.js
var AxeSource string

const AxeVersion = "4.13.0"
