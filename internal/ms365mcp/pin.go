package ms365mcp

import _ "embed"

// Version is the one release the preset installs: the newest release at the
// time of pinning (project lead, 2026-11-10: "use the newest ms-365 MCP server from
// softeria"). The lockfile pins every transitive package with its sha512
// integrity, and npm ci verifies each one.
const Version = "0.182.2"

// PackageIntegrity is the registry's sha512 for the pinned tarball
// (npm view @softeria/ms-365-mcp-server@0.182.2 dist.integrity), checked
// against the embedded lockfile at install time.
const PackageIntegrity = "sha512-kTu2bpX//2rYubh/t8yvgg1ky6xWcpHfvyAIpupkWzXngIaK4e6lObfZ+0suJ0bdVQCiJIkVr7Y+qfnhCE3sJw=="

// ExpectedLicense is checked against the installed package.json.
const ExpectedLicense = "MIT"

//go:embed lock/package.json
var lockPackageJSON []byte

//go:embed lock/package-lock.json
var lockFile []byte
