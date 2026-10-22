//go:build !unix

package jobguard

import "io"

func WorkerMain([]string, io.Reader, io.Writer, io.Writer) (bool, int) { return false, 0 }
