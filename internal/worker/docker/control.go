// Inspects, starts, stops and removes whole containers, for tools that restart Mayfly itself.

package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Control manages whole containers through the Engine API, for tools that start and stop Mayfly itself
// (bench serve). Worker containers go through Backend instead.
type Control struct {
	e *engine
}

// Container is the part of a container's inspect output needed to start a copy of it.
type Container struct {
	ID       string
	Image    string
	Running  bool
	Env      []string
	User     string
	GroupAdd []string
	Binds    []string
	Network  string
	ReadOnly bool
}

// RunSpec describes a container to create and start. Aliases are its names on Network.
type RunSpec struct {
	Image      string
	Entrypoint []string
	Cmd        []string
	Env        []string
	User       string
	GroupAdd   []string
	Binds      []string
	Network    string
	Aliases    []string
	ReadOnly   bool
	Labels     map[string]string
}

// NewControl returns a Control that talks to the daemon on the Unix socket at path.
func NewControl(socket string) *Control {
	return &Control{e: newSocketEngine(socket)}
}

// Inspect returns the container called name; found is false when there is none.
func (c *Control) Inspect(ctx context.Context, name string) (Container, bool, error) {
	var out struct {
		ID     string `json:"Id"`
		Config struct {
			Image string   `json:"Image"`
			Env   []string `json:"Env"`
			User  string   `json:"User"`
		} `json:"Config"`
		State struct {
			Running bool `json:"Running"`
		} `json:"State"`
		HostConfig struct {
			GroupAdd       []string `json:"GroupAdd"`
			NetworkMode    string   `json:"NetworkMode"`
			ReadonlyRootfs bool     `json:"ReadonlyRootfs"`
		} `json:"HostConfig"`
		Mounts []struct {
			Type        string `json:"Type"`
			Source      string `json:"Source"`
			Destination string `json:"Destination"`
			RW          bool   `json:"RW"`
		} `json:"Mounts"`
	}
	err := c.e.call(ctx, "inspect container", http.MethodGet, "/containers/"+url.PathEscape(name)+"/json", nil, &out, http.StatusOK)
	if isNotFound(err) {
		return Container{}, false, nil
	}
	if err != nil {
		return Container{}, false, err
	}
	ct := Container{ID: out.ID, Image: out.Config.Image, Running: out.State.Running, Env: out.Config.Env, User: out.Config.User,
		GroupAdd: out.HostConfig.GroupAdd, Network: out.HostConfig.NetworkMode, ReadOnly: out.HostConfig.ReadonlyRootfs}
	for _, m := range out.Mounts {
		// Only bind mounts can be copied by path; volumes would need their names.
		if m.Type != "bind" {
			continue
		}
		b := m.Source + ":" + m.Destination
		if !m.RW {
			b += ":ro"
		}
		ct.Binds = append(ct.Binds, b)
	}
	return ct, true, nil
}

// EnsureImage pulls image unless it is already present.
func (c *Control) EnsureImage(ctx context.Context, image string) error {
	ok, err := c.e.imageExists(ctx, image)
	if err != nil || ok {
		return err
	}
	return c.e.pullImage(ctx, image)
}

// Run creates a container called name from spec and starts it, returning its ID.
func (c *Control) Run(ctx context.Context, name string, spec RunSpec) (string, error) {
	type endpoint struct {
		Aliases []string `json:"Aliases,omitempty"`
	}
	body := map[string]any{
		"Image":  spec.Image,
		"Env":    spec.Env,
		"User":   spec.User,
		"Labels": spec.Labels,
		"HostConfig": map[string]any{
			"Binds":          spec.Binds,
			"GroupAdd":       spec.GroupAdd,
			"NetworkMode":    spec.Network,
			"ReadonlyRootfs": spec.ReadOnly,
		},
	}
	if spec.Entrypoint != nil {
		body["Entrypoint"] = spec.Entrypoint
	}
	if spec.Cmd != nil {
		body["Cmd"] = spec.Cmd
	}
	if spec.Network != "" {
		body["NetworkingConfig"] = map[string]any{"EndpointsConfig": map[string]endpoint{spec.Network: {Aliases: spec.Aliases}}}
	}
	var out struct {
		ID string `json:"Id"`
	}
	if err := c.e.call(ctx, "create", http.MethodPost, "/containers/create?name="+url.QueryEscape(name), body, &out, http.StatusCreated); err != nil {
		return "", err
	}
	if err := c.e.startContainer(ctx, out.ID); err != nil {
		return out.ID, err
	}
	return out.ID, nil
}

// Start starts the existing container name; one already running is not an error.
func (c *Control) Start(ctx context.Context, name string) error {
	err := c.e.call(ctx, "start", http.MethodPost, "/containers/"+url.PathEscape(name)+"/start", nil, nil, http.StatusNoContent)
	if notModified(err) {
		return nil
	}
	return err
}

// Stop stops the container name, giving it grace to exit before it is killed; a stopped one is not an error.
func (c *Control) Stop(ctx context.Context, name string, grace time.Duration) error {
	path := "/containers/" + url.PathEscape(name) + "/stop?t=" + strconv.Itoa(int(grace.Seconds()))
	err := c.e.call(ctx, "stop", http.MethodPost, path, nil, nil, http.StatusNoContent)
	if notModified(err) || isNotFound(err) {
		return nil
	}
	return err
}

// Remove force-removes the container name; a missing one is not an error.
func (c *Control) Remove(ctx context.Context, name string) error {
	return c.e.removeContainer(ctx, url.PathEscape(name))
}

// Wait blocks until the container name exits and returns its exit code.
func (c *Control) Wait(ctx context.Context, name string) (int, error) {
	var out struct {
		StatusCode int `json:"StatusCode"`
	}
	err := c.e.call(ctx, "wait", http.MethodPost, "/containers/"+url.PathEscape(name)+"/wait", nil, &out, http.StatusOK)
	if err != nil {
		return 0, fmt.Errorf("docker wait %s: %w", name, err)
	}
	return out.StatusCode, nil
}

// WorkersMemory returns the memory used by every running Mayfly worker, summed, without the page cache the
// kernel can drop, as `docker stats` counts it. Workers that stop while being read are skipped.
func (c *Control) WorkersMemory(ctx context.Context) (uint64, error) {
	filters, err := json.Marshal(map[string][]string{"label": {LabelJobID}})
	if err != nil {
		return 0, err
	}
	var list []struct {
		ID string `json:"Id"`
	}
	if err := c.e.call(ctx, "list workers", http.MethodGet, "/containers/json?filters="+url.QueryEscape(string(filters)), nil, &list, http.StatusOK); err != nil {
		return 0, err
	}
	var total uint64
	for _, w := range list {
		var s struct {
			Memory struct {
				Usage uint64            `json:"usage"`
				Stats map[string]uint64 `json:"stats"`
			} `json:"memory_stats"`
		}
		// one-shot: a single sample, instead of waiting for a second one to compute CPU usage.
		path := "/containers/" + url.PathEscape(w.ID) + "/stats?stream=false&one-shot=true"
		if err := c.e.call(ctx, "worker stats", http.MethodGet, path, nil, &s, http.StatusOK); err != nil {
			var e *engineError
			if errors.As(err, &e) && e.Status == http.StatusNotFound {
				continue
			}
			return 0, err
		}
		// inactive_file on cgroup v2, total_inactive_file on v1.
		inactive := max(s.Memory.Stats["inactive_file"], s.Memory.Stats["total_inactive_file"])
		total += s.Memory.Usage - min(inactive, s.Memory.Usage)
	}
	return total, nil
}

// notModified reports whether err is the daemon's 304: the container was already in the asked state.
func notModified(err error) bool {
	var e *engineError
	return errors.As(err, &e) && e.Status == http.StatusNotModified
}
