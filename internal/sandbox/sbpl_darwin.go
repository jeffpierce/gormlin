package sandbox

const sandboxExec = "/usr/bin/sandbox-exec"

func (c *Confiner) wrap(l launchSpec, exe string, args []string) (wrapped, error) {
	profile := sbplProfile(l)
	if l.project != nil {
		if err := projectSandboxProbe(func(start func()) { start() }, sandboxExec, l.workspace, []string{"-p", profile, "/usr/bin/true"}); err != nil {
			return wrapped{}, err
		}
	}
	out := []string{"-p", profile, exe}
	return wrapped{exe: sandboxExec, args: append(out, args...), mechanism: "sandbox-exec"}, nil
}
