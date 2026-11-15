package appserver

import (
	"github.com/jeffpierce/gormlin/internal/provider/codex/launchspec"
	"os"
)

func resolveLaunchOptions(opts Options) (Options, error) {
	if opts.CommandBinary != "" {
		opts.CommandPrefix = append([]string(nil), opts.CommandPrefix...)
		return opts, nil
	}
	env := opts.Env
	if env == nil {
		env = os.Environ()
	}
	binary, prefix, err := launchspec.Resolve(opts.Binary, env)
	opts.CommandBinary, opts.CommandPrefix = binary, prefix
	return opts, err
}

func launchArgs(opts Options) []string { return launchspec.Args(opts.CommandPrefix, "app-server") }
