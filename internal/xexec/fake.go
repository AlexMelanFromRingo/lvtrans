package xexec

import (
	"context"
	"io"
)

type FakeCall struct {
	Name string
	Args []string
}

type FakeResponse struct {
	Stdout string
	Stderr string
	Err    error
}

type FakeRunner struct {
	Calls     []FakeCall
	Responses []FakeResponse
	idx       int
}

func (f *FakeRunner) Run(ctx context.Context, name string, args []string, stdout, stderr io.Writer) error {
	f.Calls = append(f.Calls, FakeCall{Name: name, Args: args})

	var resp FakeResponse
	if f.idx < len(f.Responses) {
		resp = f.Responses[f.idx]
	}
	f.idx++

	if stdout != nil && resp.Stdout != "" {
		io.WriteString(stdout, resp.Stdout)
	}
	if stderr != nil && resp.Stderr != "" {
		io.WriteString(stderr, resp.Stderr)
	}
	return resp.Err
}
