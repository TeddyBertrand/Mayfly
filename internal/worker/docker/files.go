// Reads single files out of a stopped worker through the Engine API's archive endpoint.

package docker

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
)

// ErrFileTooLarge means a file in the worker is bigger than the caller allowed.
var ErrFileTooLarge = errors.New("file larger than the allowed size")

// FileReader reads files from a worker's disk. The files were written by a job, so they are untrusted.
type FileReader interface {
	// ReadFile returns the file at path, or an error wrapping fs.ErrNotExist when there is none,
	// or ErrFileTooLarge when it is longer than maxBytes.
	ReadFile(ctx context.Context, path string, maxBytes int64) ([]byte, error)
}

// containerFiles reads files of one container.
type containerFiles struct {
	eng *engine
	id  string
}

var _ FileReader = containerFiles{}

// ReadFile returns the regular file at path in the container, read through GET /containers/{id}/archive.
func (c containerFiles) ReadFile(ctx context.Context, path string, maxBytes int64) ([]byte, error) {
	return c.eng.containerFile(ctx, c.id, path, maxBytes)
}

// containerFile fetches path as a tar stream and returns the content of its one regular file.
// The size is checked while reading, so a huge file never sits in memory.
func (e *engine) containerFile(ctx context.Context, id, path string, maxBytes int64) ([]byte, error) {
	resp, err := e.send(ctx, http.MethodGet, "/containers/"+id+"/archive?path="+url.QueryEscape(path), nil)
	if err != nil {
		return nil, &connError{fmt.Errorf("docker read file: %w", err)}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("read %s: %w", path, fs.ErrNotExist)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, readEngineError("read file", resp)
	}
	tr := tar.NewReader(resp.Body)
	hdr, err := tr.Next()
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if hdr.Typeflag != tar.TypeReg {
		return nil, fmt.Errorf("read %s: not a regular file", path)
	}
	if hdr.Size > maxBytes {
		return nil, fmt.Errorf("read %s: %w", path, ErrFileTooLarge)
	}
	return io.ReadAll(io.LimitReader(tr, maxBytes))
}
