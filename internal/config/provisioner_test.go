// Tests loading the provisioner settings: defaults, overrides and invalid values.

package config

import (
	"reflect"
	"testing"
	"time"
)

// TestLoadProvisioner checks defaults, overrides and rejection of missing or invalid values.
func TestLoadProvisioner(t *testing.T) {
	const testVersion = "0.4.0"
	files := fakeFS(map[string]string{"/key.pem": "PEM-BYTES\n"})
	base := map[string]string{"MAYFLY_APP_ID": "5714458", "MAYFLY_APP_KEY_FILE": "/key.pem"}
	with := func(extra map[string]string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}

	tests := []struct {
		name    string
		env     map[string]string
		want    ProvisionerConfig
		wantErr bool
	}{
		{
			name: "defaults",
			env:  base,
			want: ProvisionerConfig{
				App:    GitHubApp{ID: 5714458, Key: []byte("PEM-BYTES"), APIURL: DefaultGitHubAPIURL},
				Docker: Docker{Socket: DefaultDockerSocket}, WorkerImage: WorkerImageRepo + ":" + testVersion,
				WorkerTimeout: DefaultWorkerTimeout, Workers: 2, QueueSize: 100, PoolSize: 1,
				PoolMax: 2, PoolIdleTimeout: 30 * time.Minute,
				TmpfsBytes: DefaultWorkerTmpfs, WorkerMemoryBytes: 2 << 30, WorkerPids: 4096, LearnedQuiet: DefaultLearnedQuiet, LearnedEvictAfter: DefaultLearnedEvictAfter, LearnedMaxRepos: DefaultLearnedMaxRepos,
			},
		},
		{
			name: "pool max follows pool size",
			env:  with(map[string]string{"MAYFLY_POOL_SIZE": "3"}),
			want: ProvisionerConfig{
				App:    GitHubApp{ID: 5714458, Key: []byte("PEM-BYTES"), APIURL: DefaultGitHubAPIURL},
				Docker: Docker{Socket: DefaultDockerSocket}, WorkerImage: WorkerImageRepo + ":" + testVersion,
				WorkerTimeout: DefaultWorkerTimeout, Workers: 2, QueueSize: 100, PoolSize: 3,
				PoolMax: 6, PoolIdleTimeout: 30 * time.Minute,
				TmpfsBytes: DefaultWorkerTmpfs, WorkerMemoryBytes: DefaultWorkerMemory, WorkerPids: DefaultWorkerPids, LearnedQuiet: DefaultLearnedQuiet, LearnedEvictAfter: DefaultLearnedEvictAfter, LearnedMaxRepos: DefaultLearnedMaxRepos,
			},
		},
		{
			name: "tmpfs zero keeps workers on disk",
			env:  with(map[string]string{"MAYFLY_WORKER_TMPFS_SIZE": "0"}),
			want: ProvisionerConfig{
				App:    GitHubApp{ID: 5714458, Key: []byte("PEM-BYTES"), APIURL: DefaultGitHubAPIURL},
				Docker: Docker{Socket: DefaultDockerSocket}, WorkerImage: WorkerImageRepo + ":" + testVersion,
				WorkerTimeout: DefaultWorkerTimeout, Workers: 2, QueueSize: 100, PoolSize: 1,
				PoolMax: 2, PoolIdleTimeout: 30 * time.Minute,
				WorkerMemoryBytes: DefaultWorkerMemory, WorkerPids: DefaultWorkerPids, LearnedQuiet: DefaultLearnedQuiet, LearnedEvictAfter: DefaultLearnedEvictAfter, LearnedMaxRepos: DefaultLearnedMaxRepos,
			},
		},
		{
			name: "default tmpfs shrinks with a lowered memory limit",
			env:  with(map[string]string{"MAYFLY_WORKER_MEMORY": "1g"}),
			want: ProvisionerConfig{
				App:    GitHubApp{ID: 5714458, Key: []byte("PEM-BYTES"), APIURL: DefaultGitHubAPIURL},
				Docker: Docker{Socket: DefaultDockerSocket}, WorkerImage: WorkerImageRepo + ":" + testVersion,
				WorkerTimeout: DefaultWorkerTimeout, Workers: 2, QueueSize: 100, PoolSize: 1,
				PoolMax: 2, PoolIdleTimeout: 30 * time.Minute,
				TmpfsBytes: 1 << 30 / 100 * defaultTmpfsMemoryPercent, WorkerMemoryBytes: 1 << 30, WorkerPids: DefaultWorkerPids, LearnedQuiet: DefaultLearnedQuiet, LearnedEvictAfter: DefaultLearnedEvictAfter, LearnedMaxRepos: DefaultLearnedMaxRepos,
			},
		},
		{
			name: "overrides",
			env: with(map[string]string{
				"MAYFLY_GITHUB_API_URL": "http://gh.local", "MAYFLY_DOCKER_SOCKET": "/tmp/d.sock",
				"MAYFLY_WORKER_IMAGE": "img:1", "MAYFLY_WORKER_NETWORK": "mayfly-workers",
				"MAYFLY_WORKER_TIMEOUT": "1h", "MAYFLY_WORKERS": "4", "MAYFLY_QUEUE_SIZE": "10",
				"MAYFLY_POOL_REPOS": "octo/a, octo/b,Octo/A", "MAYFLY_POOL_SIZE": "3",
				"MAYFLY_POOL_MAX": "3", "MAYFLY_POOL_IDLE_TIMEOUT": "10m",
				"MAYFLY_CACHE_URL": "http://cache:3000", "MAYFLY_WORKER_TMPFS_SIZE": "1500M",
				"MAYFLY_GO_PROXY_URL": "http://goproxy:3000", "MAYFLY_NPM_REGISTRY_URL": "http://npm-proxy:4873/", "MAYFLY_PYPI_INDEX_URL": "http://pypi-proxy:5000/index",
				"MAYFLY_HOST_TAG": "azure-1", "MAYFLY_WORKER_MEMORY": "3g", "MAYFLY_WORKER_CPUS": "1.5",
				"MAYFLY_WORKER_PIDS": "512", "MAYFLY_TRUSTED_PUBLIC_REPOS": "octo/open",
				"MAYFLY_LEARNED_FILE": "/var/lib/mayfly/learned.json", "MAYFLY_LEARNED_QUIET": "2m", "MAYFLY_LEARNED_EVICT_AFTER": "24h", "MAYFLY_LEARNED_MAX_REPOS": "4",
			}),
			want: ProvisionerConfig{
				App:    GitHubApp{ID: 5714458, Key: []byte("PEM-BYTES"), APIURL: "http://gh.local"},
				Docker: Docker{Socket: "/tmp/d.sock"}, WorkerImage: "img:1", WorkerNetwork: "mayfly-workers",
				WorkerTimeout: time.Hour, Workers: 4, QueueSize: 10,
				PoolRepos: []string{"octo/a", "octo/b"}, PoolSize: 3, PoolMax: 3, PoolIdleTimeout: 10 * time.Minute,
				CacheURL: "http://cache:3000/", TmpfsBytes: 1500 << 20,
				GoProxyURL: "http://goproxy:3000/", NPMRegistryURL: "http://npm-proxy:4873/", PyPIIndexURL: "http://pypi-proxy:5000/index/",
				HostTag: "azure-1", WorkerMemoryBytes: 3 << 30, WorkerNanoCPUs: 1_500_000_000, WorkerPids: 512,
				TrustedPublicRepos: []string{"octo/open"}, LearnedFile: "/var/lib/mayfly/learned.json", LearnedQuiet: 2 * time.Minute, LearnedEvictAfter: 24 * time.Hour, LearnedMaxRepos: 4,
			},
		},
		{name: "learned max repos zero", env: with(map[string]string{"MAYFLY_LEARNED_MAX_REPOS": "0"}), wantErr: true},
		{name: "learned max repos not a number", env: with(map[string]string{"MAYFLY_LEARNED_MAX_REPOS": "many"}), wantErr: true},
		{name: "learned evict after negative", env: with(map[string]string{"MAYFLY_LEARNED_EVICT_AFTER": "-1h"}), wantErr: true},
		{name: "learned evict after not a duration", env: with(map[string]string{"MAYFLY_LEARNED_EVICT_AFTER": "never"}), wantErr: true},
		{name: "learned quiet negative", env: with(map[string]string{"MAYFLY_LEARNED_QUIET": "-1m"}), wantErr: true},
		{name: "learned quiet not a duration", env: with(map[string]string{"MAYFLY_LEARNED_QUIET": "soon"}), wantErr: true},
		{name: "learned file relative", env: with(map[string]string{"MAYFLY_LEARNED_FILE": "learned.json"}), wantErr: true},
		{name: "trusted public repo without owner", env: with(map[string]string{"MAYFLY_TRUSTED_PUBLIC_REPOS": "open"}), wantErr: true},
		{name: "tmpfs at the memory limit", env: with(map[string]string{"MAYFLY_WORKER_TMPFS_SIZE": "2g"}), wantErr: true},
		{name: "tmpfs above a lowered memory limit", env: with(map[string]string{"MAYFLY_WORKER_MEMORY": "1g", "MAYFLY_WORKER_TMPFS_SIZE": "1500m"}), wantErr: true},
		{name: "memory zero", env: with(map[string]string{"MAYFLY_WORKER_MEMORY": "0"}), wantErr: true},
		{name: "cpus zero", env: with(map[string]string{"MAYFLY_WORKER_CPUS": "0"}), wantErr: true},
		{name: "cpus negative", env: with(map[string]string{"MAYFLY_WORKER_CPUS": "-1"}), wantErr: true},
		{name: "cpus not a number", env: with(map[string]string{"MAYFLY_WORKER_CPUS": "two"}), wantErr: true},
		{name: "cpus NaN", env: with(map[string]string{"MAYFLY_WORKER_CPUS": "NaN"}), wantErr: true},
		{name: "cpus infinite", env: with(map[string]string{"MAYFLY_WORKER_CPUS": "Inf"}), wantErr: true},
		{name: "pids zero", env: with(map[string]string{"MAYFLY_WORKER_PIDS": "0"}), wantErr: true},
		{name: "host tag uppercase", env: with(map[string]string{"MAYFLY_HOST_TAG": "Azure"}), wantErr: true},
		{name: "host tag edge dash", env: with(map[string]string{"MAYFLY_HOST_TAG": "azure-"}), wantErr: true},
		{name: "host tag with slash", env: with(map[string]string{"MAYFLY_HOST_TAG": "a/b"}), wantErr: true},
		{name: "host tag too long", env: with(map[string]string{"MAYFLY_HOST_TAG": "abcdefghijklmnopq"}), wantErr: true}, {name: "go proxy list", env: with(map[string]string{"MAYFLY_GO_PROXY_URL": "http://goproxy:3000,direct"}), wantErr: true},
		{name: "pypi index without host", env: with(map[string]string{"MAYFLY_PYPI_INDEX_URL": "http:///"}), wantErr: true},
		{name: "npm registry without host", env: with(map[string]string{"MAYFLY_NPM_REGISTRY_URL": "http:///"}), wantErr: true},
		{name: "tmpfs size in bytes", env: with(map[string]string{"MAYFLY_WORKER_TMPFS_SIZE": "abc"}), wantErr: true},
		{name: "tmpfs size zero", env: with(map[string]string{"MAYFLY_WORKER_TMPFS_SIZE": "0g"}), wantErr: true},
		{name: "tmpfs size unit only", env: with(map[string]string{"MAYFLY_WORKER_TMPFS_SIZE": "g"}), wantErr: true},
		{name: "tmpfs size overflow", env: with(map[string]string{"MAYFLY_WORKER_TMPFS_SIZE": "99999999999999g"}), wantErr: true},
		{name: "cache url without scheme", env: with(map[string]string{"MAYFLY_CACHE_URL": "cache:3000"}), wantErr: true},
		{name: "cache url with query", env: with(map[string]string{"MAYFLY_CACHE_URL": "http://cache:3000/?a=1"}), wantErr: true},
		{name: "pool max below size", env: with(map[string]string{"MAYFLY_POOL_SIZE": "3", "MAYFLY_POOL_MAX": "2"}), wantErr: true},
		{name: "bad pool idle timeout", env: with(map[string]string{"MAYFLY_POOL_IDLE_TIMEOUT": "soon"}), wantErr: true},
		{
			name:    "pool idle timeout not below worker timeout",
			env:     with(map[string]string{"MAYFLY_WORKER_TIMEOUT": "20m", "MAYFLY_POOL_IDLE_TIMEOUT": "20m"}),
			wantErr: true,
		},
		{name: "pool repo without owner", env: with(map[string]string{"MAYFLY_POOL_REPOS": "octo/a,b"}), wantErr: true},
		{name: "pool repo empty entry", env: with(map[string]string{"MAYFLY_POOL_REPOS": "octo/a,"}), wantErr: true},
		{name: "pool repo too deep", env: with(map[string]string{"MAYFLY_POOL_REPOS": "octo/a/b"}), wantErr: true},
		{name: "zero pool size", env: with(map[string]string{"MAYFLY_POOL_SIZE": "0"}), wantErr: true},
		{name: "missing app id", env: map[string]string{"MAYFLY_APP_KEY_FILE": "/key.pem"}, wantErr: true},
		{name: "bad app id", env: with(map[string]string{"MAYFLY_APP_ID": "abc"}), wantErr: true},
		{name: "missing key", env: map[string]string{"MAYFLY_APP_ID": "1"}, wantErr: true},
		{name: "zero workers", env: with(map[string]string{"MAYFLY_WORKERS": "0"}), wantErr: true},
		{name: "bad timeout", env: with(map[string]string{"MAYFLY_WORKER_TIMEOUT": "forever"}), wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := LoadProvisioner(func(k string) string { return tt.env[k] }, files, testVersion)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestLoadLearnedQuiet checks the default, an explicit value and 0, which turns rebuilding off.
func TestLoadLearnedQuiet(t *testing.T) {
	for v, want := range map[string]time.Duration{"": DefaultLearnedQuiet, "90s": 90 * time.Second, "0": 0} {
		got, err := loadLearnedQuiet(func(string) string { return v })
		if err != nil || got != want {
			t.Errorf("loadLearnedQuiet(%q) = %v, %v; want %v", v, got, err, want)
		}
	}
}

// TestLoadLearnedEvictAfter checks the default, an explicit value and 0, which turns eviction off.
func TestLoadLearnedEvictAfter(t *testing.T) {
	for v, want := range map[string]time.Duration{"": DefaultLearnedEvictAfter, "36h": 36 * time.Hour, "0": 0} {
		got, err := loadLearnedEvictAfter(func(string) string { return v })
		if err != nil || got != want {
			t.Errorf("loadLearnedEvictAfter(%q) = %v, %v; want %v", v, got, err, want)
		}
	}
}

// TestParseHostTagLength checks the length limit is inclusive and single characters are accepted.
func TestParseHostTagLength(t *testing.T) {
	for _, v := range []string{"a", "abcdefghijklmnop"} {
		if got, err := parseHostTag(v); err != nil || got != v {
			t.Errorf("parseHostTag(%q) = %q, %v; want it accepted", v, got, err)
		}
	}
}
