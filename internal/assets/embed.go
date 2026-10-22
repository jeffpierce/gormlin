package assets

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var embedded embed.FS

// BuildVersion is the application version embedded in the packaged binary.
var BuildVersion = "dev"

// BuildTime is the build timestamp embedded in the packaged binary.
var BuildTime = ""

// BuildCommit is the source revision embedded in the packaged binary.
var BuildCommit = ""

// CEFBuild is the exact pinned CEF distribution embedded in the packaged binary.
var CEFBuild = ""

// Bundle returns the embedded frontend tree rooted at dist/.
func Bundle() fs.FS {
	bundle, err := fs.Sub(embedded, "dist")
	if err != nil {
		panic(err)
	}
	return bundle
}

// IsPlaceholder reports whether f contains only the placeholder marker file.
func IsPlaceholder(f fs.FS) bool {
	entries, err := fs.ReadDir(f, ".")
	if err != nil || len(entries) != 1 {
		return false
	}

	entry := entries[0]
	return entry.Name() == "PLACEHOLDER.txt" && !entry.IsDir()
}
