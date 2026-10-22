//go:build unix

package jobprocess

import "os"

type processPipes struct {
	out, stderr       *os.File
	input, outW, errW *os.File
}

func createPipes() (*processPipes, error) {
	p := &processPipes{}
	fail := func(stage string, err error) (*processPipes, error) {
		p.closeChildEnds()
		p.closeReaders()
		return nil, failure(stage, err)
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

func (p *processPipes) closeReaders() {
	if p.out != nil {
		_ = p.out.Close()
	}
	if p.stderr != nil {
		_ = p.stderr.Close()
	}
}
