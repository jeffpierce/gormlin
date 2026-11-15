package managedprocess

// Executable is the exact resolved program captured by this launcher snapshot.
func (l *Launcher) Executable() string {
	if l == nil {
		return ""
	}
	return l.binary
}

// Snapshot resolves an installation once, before a broker key is constructed.
// The returned launcher is immutable: every process it creates and every
// participant sharing that process observes the same executable identity.
func (l *Launcher) Snapshot() (*Launcher, error) {
	if l == nil {
		return nil, failure("launcher_missing")
	}
	if l.resolveBinary == nil {
		return l, nil
	}
	path, err := l.resolveBinary()
	if err != nil {
		return nil, err
	}
	fixed, err := New(Options{Binary: path, BaseEnv: l.env, ClientVersion: l.version, Logger: l.log, GuardLogPath: l.guardLogPath})
	if err != nil {
		return nil, err
	}
	fixed.versionOwner = l.ensureVersionOwner()
	return fixed, nil
}
