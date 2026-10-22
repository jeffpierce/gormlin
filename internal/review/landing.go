package review

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type LandingReceipt struct {
	Commit       string `json:"commit"`
	Ref          string `json:"ref"`
	IndexApplied bool   `json:"index_applied"`
}

// Land commits only retained approved bytes through a private Git index. The
// real index lock protects unrelated staged entries; update-ref compares the
// exact retained base. Worktree files are never rewritten. Record must durably
// retain the commit/ref before the first ref effect, enabling reconciliation.
func Land(ctx context.Context, proposal Proposal, record func(LandingReceipt) error) (receipt LandingReceipt, err error) {
	return LandWithCoAuthors(ctx, proposal, nil, record)
}

// LandWithCoAuthors uses only complete operator-configured Git trailer lines.
func LandWithCoAuthors(ctx context.Context, proposal Proposal, coAuthors []string, record func(LandingReceipt) error) (receipt LandingReceipt, err error) {
	if err = proposal.verifyOrigin(); err != nil {
		return receipt, err
	}
	if err = proposal.singleRepository(); err != nil {
		return receipt, err
	}
	return landWithCheckAttributed(ctx, proposal, proposal.Snapshot.CheckCurrent, coAuthors, record)
}

func landWithCheck(ctx context.Context, proposal Proposal, check func(context.Context) error, record func(LandingReceipt) error) (LandingReceipt, error) {
	return landWithCheckAttributed(ctx, proposal, check, nil, record)
}

func landWithCheckAttributed(ctx context.Context, proposal Proposal, check func(context.Context) error, coAuthors []string, record func(LandingReceipt) error) (receipt LandingReceipt, err error) {
	snapshot := proposal.Snapshot
	if err = snapshot.Verify(); err != nil {
		return receipt, err
	}
	root, err := repositoryRoot(ctx, snapshot.Repository)
	if err != nil {
		return receipt, err
	}
	if err = check(ctx); err != nil {
		return receipt, err
	}
	ref, err := gitText(ctx, root, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		return receipt, errors.New("review: landing requires a checked-out branch")
	}
	index, err := gitText(ctx, root, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return receipt, err
	}
	lock, err := os.OpenFile(index+".lock", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return receipt, fmt.Errorf("review: acquire repository index lock: %w", err)
	}
	ownedLock := true
	defer func() {
		_ = lock.Close()
		if ownedLock {
			_ = os.Remove(index + ".lock")
		}
	}()
	original, err := readIndex(index)
	if err != nil {
		return receipt, err
	}
	dir, err := os.MkdirTemp(filepath.Dir(index), "gormlin-landing-")
	if err != nil {
		return receipt, err
	}
	defer os.RemoveAll(dir)
	commitIndex, nextIndex := filepath.Join(dir, "commit-index"), filepath.Join(dir, "next-index")
	if _, err = gitInvocation(ctx, root, 4096, commitIndex, nil, "read-tree", snapshot.BaseCommit); err != nil {
		return receipt, err
	}
	if err = os.WriteFile(nextIndex, original, 0600); err != nil {
		return receipt, err
	}
	if _, err = gitInvocation(ctx, root, 4096, nextIndex, nil, "update-index", "--no-split-index"); err != nil {
		return receipt, err
	}
	for _, file := range snapshot.Files {
		if err = applyIndexImage(ctx, root, commitIndex, file.Path, file.After); err != nil {
			return receipt, err
		}
		if err = applyIndexImage(ctx, root, nextIndex, file.Path, file.After); err != nil {
			return receipt, err
		}
	}
	tree, err := gitInvocation(ctx, root, 4096, commitIndex, nil, "write-tree")
	if err != nil {
		return receipt, err
	}
	message := landingMessage(proposal, coAuthors)
	commit, err := gitInvocation(ctx, root, 4096, "", []byte(message), "commit-tree", strings.TrimSpace(string(tree)), "-p", snapshot.BaseCommit)
	if err != nil {
		return receipt, err
	}
	receipt.Commit, receipt.Ref = strings.TrimSpace(string(commit)), ref
	if err = check(ctx); err != nil {
		return receipt, err
	}
	currentRef, err := gitText(ctx, root, "symbolic-ref", "--quiet", "HEAD")
	if err != nil || currentRef != ref {
		return receipt, errors.New("review: checked-out branch changed before landing")
	}
	next, err := readIndex(nextIndex)
	if err != nil {
		return receipt, err
	}
	if _, err = lock.Write(next); err != nil {
		return receipt, err
	}
	if err = lock.Sync(); err != nil {
		return receipt, err
	}
	if err = lock.Close(); err != nil {
		return receipt, err
	}
	if record == nil {
		return receipt, errors.New("review: durable landing receipt writer unavailable")
	}
	if err = record(receipt); err != nil {
		return receipt, err
	}
	if _, err = gitBytes(ctx, root, "update-ref", "-m", "Gormlin approved changeset "+string(proposal.ID), ref, receipt.Commit, snapshot.BaseCommit); err != nil {
		return receipt, err
	}
	currentRef, err = gitText(ctx, root, "symbolic-ref", "--quiet", "HEAD")
	if err != nil || currentRef != ref {
		return receipt, errors.New("review: branch changed after ref update; index reconciliation required")
	}
	if err = os.Rename(index+".lock", index); err != nil {
		return receipt, fmt.Errorf("review: commit updated; index reconciliation required: %w", err)
	}
	ownedLock = false
	receipt.IndexApplied = true
	return receipt, nil
}

func landingMessage(proposal Proposal, coAuthors []string) string {
	message := proposal.Intent + "\n\nGormlin-Review: " + string(proposal.ID) + "\nGormlin-Digest: " + proposal.Snapshot.Digest
	if proposal.RunSet != nil {
		message += "\nGormlin-Run-Review-Digest: " + proposal.RunSet.Digest
	}
	for _, line := range coAuthors {
		if strings.HasPrefix(line, "Co-Authored-By: ") && !strings.ContainsAny(line, "\r\n\x00") {
			message += "\n" + line
		}
	}
	return message + "\n"
}

func applyIndexImage(ctx context.Context, root, index, path string, image FileImage) error {
	if !image.Exists {
		_, err := gitInvocation(ctx, root, 4096, index, nil, "update-index", "--force-remove", "--", path)
		return err
	}
	if digest(image.Content) != image.SHA256 {
		return errors.New("review: retained landing content digest mismatch")
	}
	oid, err := gitInvocation(ctx, root, 4096, "", image.Content, "hash-object", "-w", "--stdin")
	if err != nil {
		return err
	}
	_, err = gitInvocation(ctx, root, 4096, index, nil, "update-index", "--add", "--cacheinfo", image.Mode, strings.TrimSpace(string(oid)), path)
	return err
}

func readIndex(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 64<<20 {
		return nil, errors.New("review: Git index exceeds supported bound")
	}
	return os.ReadFile(path)
}
