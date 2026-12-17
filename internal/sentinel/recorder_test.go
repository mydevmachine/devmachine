package sentinel

import (
	"context"
	"io"
)

type recorder struct{ last string }

func (r *recorder) Run(_ context.Context, command string) (string, error) {
	r.last = command
	return "", nil
}

func (r *recorder) RunInput(_ context.Context, command string, _ io.Reader) (string, error) {
	r.last = command
	return "", nil
}

func (r *recorder) Stream(_ context.Context, command string, _, _ io.Writer) error {
	r.last = command
	return nil
}

func (r *recorder) Upload(context.Context, string, io.Reader) error { return nil }
func (r *recorder) Close() error                                    { return nil }
