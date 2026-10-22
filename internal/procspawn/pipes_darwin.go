//go:build darwin

package procspawn

import (
	"errors"
	"io"
	"os"
	"sync"
	"syscall"
)

// childDescriptors returns the parent descriptor for each child fd 0..n, in
// order, creating pipes and copy goroutines for non-file readers/writers.
func (c *Cmd) childDescriptors() ([]int, error) {
	stdin, err := c.inputFile(c.Stdin)
	if err != nil {
		return nil, err
	}
	stdout, err := c.outputFile(c.Stdout)
	if err != nil {
		return nil, err
	}
	stderr := stdout
	if c.Stderr == nil || !sameWriter(c.Stderr, c.Stdout) {
		if stderr, err = c.outputFile(c.Stderr); err != nil {
			return nil, err
		}
	}
	fds := []int{int(stdin.Fd()), int(stdout.Fd()), int(stderr.Fd())}
	for _, f := range c.ExtraFiles {
		if f == nil {
			fds = append(fds, -1)
		} else {
			fds = append(fds, int(f.Fd()))
		}
	}
	return fds, nil
}

func (c *Cmd) inputFile(r io.Reader) (*os.File, error) {
	switch v := r.(type) {
	case nil:
		f, err := os.Open(os.DevNull)
		if err != nil {
			return nil, err
		}
		c.childFiles = append(c.childFiles, f)
		return f, nil
	case *os.File:
		return v, nil
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	c.childFiles = append(c.childFiles, pr)
	c.parentFiles = append(c.parentFiles, pw)
	c.copiers = append(c.copiers, func() error {
		_, err := io.Copy(pw, r)
		if errors.Is(err, syscall.EPIPE) || errors.Is(err, os.ErrClosed) {
			err = nil // the child may exit without reading all of its input
		}
		if cerr := pw.Close(); err == nil && cerr != nil && !errors.Is(cerr, os.ErrClosed) {
			err = cerr
		}
		return err
	})
	return pr, nil
}

func (c *Cmd) outputFile(w io.Writer) (*os.File, error) {
	switch v := w.(type) {
	case nil:
		f, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
		if err != nil {
			return nil, err
		}
		c.childFiles = append(c.childFiles, f)
		return f, nil
	case *os.File:
		return v, nil
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	c.childFiles = append(c.childFiles, pw)
	c.parentFiles = append(c.parentFiles, pr)
	c.copiers = append(c.copiers, func() error {
		_, err := io.Copy(w, pr)
		if errors.Is(err, os.ErrClosed) {
			err = nil // closed by Wait after WaitDelay
		}
		return err
	})
	return pw, nil
}

// StdinPipe mirrors exec.Cmd.StdinPipe; Wait closes the pipe.
func (c *Cmd) StdinPipe() (io.WriteCloser, error) {
	if c.Stdin != nil {
		return nil, errors.New("exec: Stdin already set")
	}
	if c.Process != nil {
		return nil, errors.New("exec: StdinPipe after process started")
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	c.Stdin = pr
	c.childFiles = append(c.childFiles, pr)
	wc := &closeOnce{File: pw}
	c.parentFiles = append(c.parentFiles, wc)
	return wc, nil
}

// StdoutPipe mirrors exec.Cmd.StdoutPipe; Wait closes the pipe.
func (c *Cmd) StdoutPipe() (io.ReadCloser, error) {
	if c.Stdout != nil {
		return nil, errors.New("exec: Stdout already set")
	}
	if c.Process != nil {
		return nil, errors.New("exec: StdoutPipe after process started")
	}
	return c.outputPipe(&c.Stdout)
}

// StderrPipe mirrors exec.Cmd.StderrPipe; Wait closes the pipe.
func (c *Cmd) StderrPipe() (io.ReadCloser, error) {
	if c.Stderr != nil {
		return nil, errors.New("exec: Stderr already set")
	}
	if c.Process != nil {
		return nil, errors.New("exec: StderrPipe after process started")
	}
	return c.outputPipe(&c.Stderr)
}

func (c *Cmd) outputPipe(target *io.Writer) (io.ReadCloser, error) {
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	*target = pw
	c.childFiles = append(c.childFiles, pw)
	c.parentFiles = append(c.parentFiles, pr)
	return pr, nil
}

func (c *Cmd) closeParents() {
	c.parentOnce.Do(func() {
		for _, f := range c.parentFiles {
			_ = f.Close()
		}
	})
}

func closeFiles(files []*os.File) {
	for _, f := range files {
		_ = f.Close()
	}
}

type closeOnce struct {
	*os.File
	once sync.Once
	err  error
}

func (c *closeOnce) Close() error {
	c.once.Do(func() { c.err = c.File.Close() })
	return c.err
}

func sameWriter(a, b io.Writer) (same bool) {
	defer func() {
		if recover() != nil {
			same = false
		}
	}()
	return a == b
}
