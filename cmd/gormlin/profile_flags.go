package main

import (
	"errors"
	"flag"
	"os"
	"runtime"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
)

func registerProfileFlags(fs *flag.FlagSet, flags *cliFlags) {
	fs.StringVar(&flags.dataRoot, "data-root", "", "data root directory (default: Windows %LOCALAPPDATA%\\Gormlin; macOS/Linux ~/.gormlin)")
	fs.BoolVar(&flags.browserMockKeychain, "browser-mock-keychain", false, "macOS only: protect the browser profile with Chromium's mock Keychain (a fixed key) instead of the real Keychain, for unsigned local builds; reported in the cef.host.start receipt")
	fs.StringVar(&flags.adoptProfileFrom, "adopt-profile-from", "", "copy an existing Gormlin profile into the launch root, preserving the source and any initialized destination")
}

// applyBrowserKeychainFlag turns --browser-mock-keychain into the environment
// the CEF shim reads (and its helper processes inherit). The flag is refused
// where there is no Keychain to mock.
func applyBrowserKeychainFlag(flags cliFlags) error {
	if !flags.browserMockKeychain {
		return nil
	}
	if runtime.GOOS != "darwin" {
		return errors.New("--browser-mock-keychain applies only on macOS")
	}
	return os.Setenv(cef.EnvMockKeychain, "1")
}
