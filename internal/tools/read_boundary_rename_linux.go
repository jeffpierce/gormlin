package tools

import "golang.org/x/sys/unix"

func renameatNoReplace(from int, name string, to int, toName string) error {
	return unix.Renameat2(from, name, to, toName, unix.RENAME_NOREPLACE)
}
