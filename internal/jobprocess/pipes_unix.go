//go:build unix

package jobprocess

import (
	"errors"
	"os"
)

type processPipes struct {
	out, stderr       *os.File
	input, outW, errW *os.File
	readers           readerClosures
}

func createPipes() (*processPipes, error) {
	p := &processPipes{}
	fail := func(stage string, err error) (*processPipes, error) {
		p.closeChildEnds()
		return nil, errors.Join(failure(stage, err), p.closeReaders())
	}
	var err error
	p.input, err = os.Open(os.DevNull)
	if err != nil {
		return fail("stdin_null", err)
	}
	p.out, p.outW, err = os.Pipe()
	if err != nil {
		return fail("stdout_pipe", err)
	}
	p.stderr, p.errW, err = os.Pipe()
	if err != nil {
		return fail("stderr_pipe", err)
	}
	return p, nil
}

func (p *processPipes) files() []*os.File { return []*os.File{p.input, p.outW, p.errW} }

func (p *processPipes) closeChildEnds() {
	for _, file := range []*os.File{p.input, p.outW, p.errW} {
		if file != nil {
			_ = file.Close()
		}
	}
}
