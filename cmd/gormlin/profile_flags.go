package main

import "flag"

func registerProfileFlags(fs *flag.FlagSet, flags *cliFlags) {
	fs.StringVar(&flags.dataRoot, "data-root", "", "data root directory (default: Windows %LOCALAPPDATA%\\Gormlin; macOS/Linux ~/.gormlin)")
	fs.StringVar(&flags.adoptProfileFrom, "adopt-profile-from", "", "copy an existing Gormlin profile into the launch root, preserving the source and any initialized destination")
}
