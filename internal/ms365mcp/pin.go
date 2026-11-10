package ms365mcp

import _ "embed"

// Version is the one release the preset installs: the release Jeff's Codex
// runs (2026-11-10), so the sign-in asks his tenant for exactly the
// permissions it has already approved. 0.179.1 asked for five more and the
// tenant sent the sign-in to admin approval. The lockfile pins every
// transitive package with its sha512 integrity, and npm ci verifies each one.
const Version = "0.148.2"

// PackageIntegrity is the registry's sha512 for the pinned tarball
// (npm view @softeria/ms-365-mcp-server@0.148.2 dist.integrity), checked
// against the embedded lockfile at install time.
const PackageIntegrity = "sha512-gtYrPWxLU9CSKk7v26C25lQiCD6z0vxUv/Z95/rm2VTPqfMnJGUKnOHJS4fm76Wa27+HTSppQox3VES0F2stug=="

// ExpectedLicense is checked against the installed package.json.
const ExpectedLicense = "MIT"

//go:embed lock/package.json
var lockPackageJSON []byte

//go:embed lock/package-lock.json
var lockFile []byte
