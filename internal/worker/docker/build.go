// Builds an image from a generated Dockerfile through the Engine API (decision 036).

package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

const (
	// dockerfileName is the file the daemon builds from, at the root of the build context.
	dockerfileName = "Dockerfile"
	// dockerfileMode is the permission of the Dockerfile inside the context.
	dockerfileMode = 0o644
	// mediaTypeTar is the media type of a build context.
	mediaTypeTar = "application/x-tar"
)

// ImageExists reports whether image is present on the host.
func (b *Backend) ImageExists(ctx context.Context, image string) (bool, error) {
	return b.eng.imageExists(ctx, image)
}

// BuildImage builds dockerfile, which needs no other file, into an image called tag.
// It returns once the daemon finished and the image exists.
func (b *Backend) BuildImage(ctx context.Context, tag string, dockerfile []byte) error {
	return b.eng.buildImage(ctx, tag, dockerfile)
}

// buildImage sends dockerfile as a one-file build context and reads the build stream to its end.
func (e *engine) buildImage(ctx context.Context, tag string, dockerfile []byte) error {
	buildContext, err := tarDockerfile(dockerfile)
	if err != nil {
		return fmt.Errorf("docker build %s: %w", tag, err)
	}
	// forcerm removes the intermediate containers of a failed build, so it leaves nothing behind.
	query := url.Values{"t": {tag}, "rm": {"1"}, "forcerm": {"1"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.base+"/build?"+query.Encode(), buildContext)
	if err != nil {
		return fmt.Errorf("docker build %s: %w", tag, err)
	}
	req.Header.Set(headerContentType, mediaTypeTar)
	resp, err := e.http.Do(req)
	if err != nil {
		return &connError{fmt.Errorf("docker build %s: %w", tag, err)}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return readEngineError("build", resp)
	}
	if err := firstBuildError(resp.Body); err != nil {
		return fmt.Errorf("docker build %s: %w", tag, err)
	}
	// A stream cut short ends without an error line, so the image itself is the proof of success.
	ok, err := e.imageExists(ctx, tag)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("docker build %s: stream ended but the image does not exist", tag)
	}
	return nil
}

// firstBuildError reads a build's JSON stream to the end and returns the first error it reports.
// A build answers 200 as soon as it starts, so a failure only shows up as an error line in the stream.
func firstBuildError(r io.Reader) error {
	dec := json.NewDecoder(r)
	for {
		var msg struct {
			Error string `json:"error"`
		}
		err := dec.Decode(&msg)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read build stream: %w", err)
		}
		if msg.Error != "" {
			return errors.New(msg.Error)
		}
	}
}

// tarDockerfile returns a tar archive holding only dockerfile.
func tarDockerfile(dockerfile []byte) (*bytes.Reader, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	hdr := &tar.Header{Name: dockerfileName, Mode: dockerfileMode, Size: int64(len(dockerfile)), Typeflag: tar.TypeReg}
	if err := tw.WriteHeader(hdr); err != nil {
		return nil, err
	}
	if _, err := tw.Write(dockerfile); err != nil {
		return nil, err
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return bytes.NewReader(buf.Bytes()), nil
}
