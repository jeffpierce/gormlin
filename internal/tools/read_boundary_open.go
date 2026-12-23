package tools

import (
	"errors"
	"os"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// ReadPathReplaced is a path that leads to another file or folder than when it
// was checked.
const ReadPathReplaced = "replaced"

// Open checks raw and opens what the verdict allowed, then confirms the open
// handle is where the check looked: the operating system's own path for the
// handle must be allowed too. A refusal comes back as a verdict with a nil
// file and nil error; err is an open failure on an allowed path.
func (b *ReadBoundary) Open(raw string) (*os.File, ReadVerdict, error) {
	verdict := b.Check(raw)
	if lexical, err := b.lexicalPath(raw); err == nil && verdict.Allowed && b.placeOf(lexical) != nil {
		verdict = b.hold(b.placeOf(lexical), raw, verdict)
	}
	if !verdict.Allowed {
		return nil, verdict, nil
	}
	return b.OpenVerdict(verdict, raw)
}

// OpenDecided is Open for a call that opens only what it was decided about.
func (b *ReadBoundary) OpenDecided(raw string) (*os.File, ReadVerdict, error) {
	verdict := b.CheckDecided(raw)
	if !verdict.Allowed {
		return nil, verdict, nil
	}
	return b.OpenVerdict(verdict, raw)
}

// OpenVerdict opens an allowed verdict's path and confirms the handle, as Open.
func (b *ReadBoundary) OpenVerdict(verdict ReadVerdict, raw string) (*os.File, ReadVerdict, error) {
	file, err := (*os.File)(nil), verdict.missing
	if err == nil {
		file, err = localFS.open(verdict.Path)
	}
	if err != nil {
		refused, err := openFailed(raw, verdict, err)
		return nil, refused, err
	}
	opened, ok := b.confirmOpen(file, raw, verdict)
	if !ok {
		_ = file.Close()
		return nil, opened, nil
	}
	return file, opened, nil
}

// openFailed tells a path that changed since it was checked, which is a
// refusal and no error, from one that cannot be opened.
func openFailed(raw string, verdict ReadVerdict, err error) (ReadVerdict, error) {
	if errors.Is(err, pathid.ErrNetworkPath) {
		return networkAtOpenVerdict(raw, verdict.Path, err), nil
	}
	if errors.Is(err, pathid.ErrPathChanged) {
		return replacedVerdict(raw, verdict.Path, err.Error()), nil
	}
	return verdict, err
}

// confirmOpen proves an open file: where the operating system says it is must
// be allowed, and it must be the file the verdict was given for, if it was
// given for one. The verdict it returns names the file as the system does.
func (b *ReadBoundary) confirmOpen(file *os.File, raw string, verdict ReadVerdict) (ReadVerdict, bool) {
	if b == nil { // nothing to be inside of
		if !verdict.isChecked(file) {
			return replacedVerdict(raw, verdict.Path, notTheCheckedEntry), false
		}
		return verdict, true
	}
	final, err := finalPathOf(file)
	if err != nil && !errors.Is(err, pathid.ErrUnsupported) {
		// The platform can name an open file and failed to: the open is not
		// proven, so it is refused, never decided by the weaker check below.
		return changedVerdict(raw, verdict.Path, "the operating system could not name the opened file, so it was not proven inside the boundary: "+err.Error()), false
	}
	if err == nil {
		opened := b.decide(raw, final, final, false)
		if opened.Allowed {
			if !verdict.isChecked(file) {
				return replacedVerdict(raw, final, notTheCheckedEntry), false
			}
			if verdict.decided && final != verdict.Path && !verdict.stillLeads(file) {
				return replacedVerdict(raw, final, notTheDecidedPlace), false
			}
			verdict.Path = final
			return b.confirmNotCredentialLink(file, raw, verdict)
		}
		if opened.Rule == ReadRuleCredential {
			opened.Cause = "the file opened is inside a credential location (" + opened.PathClass + "): the path changed between the check and the open"
			return opened, false
		}
		return changedVerdict(raw, final, "the file opened is outside every allowed folder: the path changed between the check and the open"), false
	}
	// No handle path on this platform: the handle must be the file now at the
	// checked path, and that path must still resolve to itself.
	handleInfo, handleErr := file.Stat()
	pathInfo, pathErr := os.Stat(verdict.Path)
	again, againErr := pathid.Resolve(verdict.Path)
	if handleErr == nil && pathErr == nil && againErr == nil && again == verdict.Path && os.SameFile(handleInfo, pathInfo) && verdict.isChecked(file) {
		return b.confirmNotCredentialLink(file, raw, verdict)
	}
	return changedVerdict(raw, verdict.Path, "the file opened is not the file checked: the path changed between the check and the open"), false
}

// networkAtOpenVerdict is a path that passed the check and, by the time it was
// opened, led through a link to a network location: the walk refused the hop
// before anything there was opened.
func networkAtOpenVerdict(raw, path string, err error) ReadVerdict {
	return ReadVerdict{Path: path, PathClass: ReadPathLinkOutside, Rule: ReadRuleBoundary,
		Cause: "the path changed between the check and the open: " + err.Error(),
		Reason: readRefusalPrefix + "only inside the project folder and folders the operator added, and " + quoted(raw) +
			" changed while it was being opened and now leads to a network location, which is not opened"}
}

// changed is changedVerdict; without a boundary there is nothing to lead out of.
func (d *DirHandle) changed(raw, path, cause string) ReadVerdict {
	if d.boundary == nil {
		return replacedVerdict(raw, path, cause)
	}
	return changedVerdict(raw, path, cause)
}

func changedVerdict(raw, path, cause string) ReadVerdict {
	return ReadVerdict{Path: path, PathClass: ReadPathLinkOutside, Rule: ReadRuleBoundary, Cause: cause,
		Reason: readRefusalPrefix + "only inside the project folder and folders the operator added, and " + quoted(raw) + " changed while it was being opened and now leads outside them"}
}

const replacedPrefix = readRefusalPrefix + "only what it checked, and "

const readReplacedWords = " was replaced by something else while it was being used"

const notTheCheckedEntry = "what was opened is not the file or folder that was checked: another allowed one was in its place"

// isChecked reports whether an open file is the one the verdict was given for.
func (v ReadVerdict) isChecked(file *os.File) bool {
	if v.checked == nil {
		return true
	}
	info, err := file.Stat()
	return err == nil && os.SameFile(v.checked, info)
}

// replacedVerdict refuses what another entry took the place of, which may well
// be allowed itself.
func replacedVerdict(raw, path, cause string) ReadVerdict {
	return ReadVerdict{Path: path, PathClass: ReadPathReplaced, Rule: ReadRuleBoundary, Cause: cause,
		Reason: replacedPrefix + quoted(raw) + readReplacedWords}
}

// Target is what the entry led to when it was checked, nil for nothing.
func (v ReadVerdict) Target() os.FileInfo { return v.checked }

// Dangling distinguishes a missing link target from one we could not inspect.
func (v ReadVerdict) Dangling() bool { return v.followed && errors.Is(v.missing, os.ErrNotExist) }

// Names reports whether info is of the file or folder the verdict was given for.
func (v ReadVerdict) Names(info os.FileInfo) bool {
	return v.checked != nil && os.SameFile(v.checked, info)
}

// Replaced is the refusal of raw when it no longer leads to what the verdict
// was given for.
func (v ReadVerdict) Replaced(raw string) ReadVerdict {
	return replacedVerdict(raw, v.Path, notTheCheckedEntry)
}
