// Command cefnobrand removes the Google Chrome brand-file paths from the
// macOS CEF framework binary, so Chromium's RLZ code finds no brand and stays
// off.
//
// The CEF 156 framework reads KSBrandID from "~/Library/Google/Google Chrome
// Brand.plist", else "/Library/Google/Google Chrome Brand.plist". A Mac with
// managed Google Chrome has that file (observed: KSBrandID=GCEM). A
// non-organic brand makes RLZ write ~/Library/Application Support/Google/RLZ,
// the store Google Chrome shares, and ping clients1.google.com/tools/pso/ping
// about 90 s after boot (cef.log: "Succeeded in sending RLZ ping brand=GCEM").
// An empty brand is the Chromium default, and RLZ then does nothing at all.
//
// Both paths end in one 32-byte suffix. It is replaced by a same-length path
// that does not exist. Any count other than 2 fails the build, because a CEF
// upgrade that moved the strings would otherwise ship the ping again.
//
// usage: go run ./tools/cefnobrand <Chromium Embedded Framework binary>
package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
)

var (
	brandSuffix = []byte("Google/Google Chrome Brand.plist")
	replacement = []byte("Gormlin/rlz-disabled-brand.plist")
)

// wantCount is the user and the system brand-file path.
const wantCount = 2

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: go run ./tools/cefnobrand <Chromium Embedded Framework binary>")
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintf(os.Stderr, "cefnobrand: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("cefnobrand: replaced %d brand-file paths in %s\n", wantCount, os.Args[1])
}

func run(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if n := bytes.Count(data, brandSuffix); n != wantCount {
		return fmt.Errorf("%s holds %d copies of %q, want %d (user and system brand file): the pinned CEF changed; re-measure RLZ before shipping",
			path, n, brandSuffix, wantCount)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".cefnobrand-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(bytes.ReplaceAll(data, brandSuffix, replacement)); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Chmod(tmp.Name(), info.Mode().Perm()); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}
