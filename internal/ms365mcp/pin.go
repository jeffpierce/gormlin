package ms365mcp

import _ "embed"

// Version is the one release the preset installs. The lockfile pins every
// transitive package with its sha512 integrity, and npm ci verifies each one.
const Version = "0.179.1"

// PackageIntegrity is the registry's sha512 for the pinned tarball
// (npm view @softeria/ms-365-mcp-server@0.179.1 dist.integrity), checked
// against the embedded lockfile at install time.
const PackageIntegrity = "sha512-2kiF4ZTne/33550qUjcXuJLGjRmbNY3/tbXNVMTcVgVUlOsCKasrRdw8Y1N9mMdKarQAf/PEUOFUpQKIC2Iaig=="

// ExpectedLicense is checked against the installed package.json.
const ExpectedLicense = "MIT"

//go:embed lock/package.json
var lockPackageJSON []byte

//go:embed lock/package-lock.json
var lockFile []byte

// ToolsRegex enables only the read tools for chats, teams and channels. The
// server's --read-only flag stays on as the second gate.
const ToolsRegex = "^(list-chats|get-chat|list-chat-messages|get-chat-message|list-chat-members|list-chat-message-replies|list-joined-teams|get-team|list-team-channels|get-team-channel|list-channel-messages|get-channel-message|list-channel-message-replies|parse-teams-url)$"
