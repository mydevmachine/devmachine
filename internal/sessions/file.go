package sessions

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/mydevmachine/devmachine/internal/remote"
	"github.com/mydevmachine/devmachine/internal/upload"
)

var (
	// ErrBadFileName means a file's name is empty or cannot be one.
	ErrBadFileName = errors.New("not a file name")
	// ErrCutShort means the file ended before the size it was sent with.
	ErrCutShort = errors.New("the file did not arrive whole")
	// ErrGated means the workspace is reached through the remote gate, which
	// takes no files.
	ErrGated = errors.New("files are not sent through the remote gate: use the hub, which reaches the machine through its sentinel")
)

// File is one file to save in an account.
type File struct {
	Name string
	// Size is how many bytes Body holds. A connection that drops looks like
	// the end of the file, so the machine checks it.
	Size int64
	Body io.Reader
	// At is the time put in the name.
	At time.Time
	// SHA256, when given, is the hex SHA-256 the file must have.
	SHA256 string
}

// SaveFile puts a file in the account's uploads folder and returns the path
// it landed at. A file already there is never replaced.
func SaveFile(ctx context.Context, client remote.Client, f File) (string, error) {
	if f.Name == "" || f.Name == "." || f.Name == ".." || strings.ContainsAny(f.Name, "/\x00\r\n") {
		return "", ErrBadFileName
	}
	if isGated(client) {
		return "", ErrGated
	}
	stem, ext := upload.Name(f.Name, f.At)
	body := &counted{r: f.Body}
	path, err := upload.Send(ctx, client, upload.Request{
		Dir: upload.DefaultDir, Stem: stem, Ext: ext, Mode: "0600", Size: &f.Size, SHA256: f.SHA256,
	}, body)
	return path, saveError(body, f.Size, err)
}

// saveError says a file was cut short when its sender stopped early, rather
// than blame the machine for it.
func saveError(body *counted, size int64, err error) error {
	if err != nil && body.ended && body.n != size {
		return ErrCutShort
	}
	return err
}

type counted struct {
	r     io.Reader
	n     int64
	ended bool
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	c.ended = c.ended || err != nil
	return n, err
}
