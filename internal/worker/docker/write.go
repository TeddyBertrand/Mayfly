// Writes config files into a created worker through the Engine API's archive endpoint.

package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"path"
	"slices"
)

const (
	// runnerHome is the home folder of the runner user in the runner image, which config paths start from.
	runnerHome = "/home/runner"
	// runnerID is the user and group ID of the runner user, so a job can change the files Mayfly wrote.
	runnerID = 1001

	fileMode = 0o644
	dirMode  = 0o755
)

// filesArchive packs files, keyed by a relative path, and their parent folders into a tar owned by the runner.
func filesArchive(files map[string]string) ([]byte, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	added := map[string]bool{}
	add := func(hdr tar.Header, content string) error {
		hdr.Uid, hdr.Gid = runnerID, runnerID
		if err := tw.WriteHeader(&hdr); err != nil {
			return err
		}
		_, err := io.WriteString(tw, content)
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		var dirs []string
		for dir := path.Dir(name); dir != "." && !added[dir]; dir = path.Dir(dir) {
			added[dir] = true
			dirs = append(dirs, dir)
		}
		for _, dir := range slices.Backward(dirs) {
			if err := add(tar.Header{Typeflag: tar.TypeDir, Name: dir + "/", Mode: dirMode}, ""); err != nil {
				return nil, err
			}
		}
		content := files[name]
		if err := add(tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: fileMode, Size: int64(len(content))}, content); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// writeFiles puts files under the runner's home in the container id, through PUT /containers/{id}/archive.
func (e *engine) writeFiles(ctx context.Context, id string, files map[string]string) error {
	archive, err := filesArchive(files)
	if err != nil {
		return fmt.Errorf("docker write files: %w", err)
	}
	target := e.base + "/containers/" + id + "/archive?path=" + url.QueryEscape(runnerHome)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, target, bytes.NewReader(archive))
	if err != nil {
		return fmt.Errorf("docker write files: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-tar")
	resp, err := e.http.Do(req)
	if err != nil {
		return &connError{fmt.Errorf("docker write files: %w", err)}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return readEngineError("write files", resp)
	}
	return nil
}
