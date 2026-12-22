package tools

import "golang.org/x/sys/unix"

func renameatNoReplace(from int, name string, to int, toName string) error {
	return unix.RenameatxNp(from, name, to, toName, unix.RENAME_EXCL)
}
