// The provisioner's settings, their defaults and how they are read from the environment.

package config

import (
	"fmt"
	"math"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Provisioner defaults.
const (
	// DefaultWorkers is how many jobs are provisioned at once.
	DefaultWorkers = 2
	// DefaultQueueSize is how many jobs may wait before the receiver answers 503.
	DefaultQueueSize = 100
	// DefaultPoolSize is how many idle warm runners each pooled repository keeps (decision 025).
	DefaultPoolSize = 1
	// defaultPoolMaxFactor sets the default cap on warm runners alive per repository, as a multiple of the pool size (decision 026).
	defaultPoolMaxFactor = 2
	// DefaultWorkerMemory caps each worker's memory, tmpfs included: three times the heaviest demo job (decision 032).
	DefaultWorkerMemory = 2 * kib * kib * kib
	// DefaultWorkerTmpfs is the memory budget of each worker's tmpfs mounts, the size benchmarked on 2026-11-27 (decision 043).
	DefaultWorkerTmpfs = 1500 * kib * kib
	// defaultTmpfsMemoryPercent caps the default budget to a share of MAYFLY_WORKER_MEMORY, so the job keeps the rest.
	defaultTmpfsMemoryPercent = 75
	// tmpfsOff is the MAYFLY_WORKER_TMPFS_SIZE value that keeps workers on disk.
	tmpfsOff = "0"
	// DefaultWorkerPids caps each worker's processes: far above a build's needs, far below a fork bomb's (decision 032).
	DefaultWorkerPids = 4096
	// nanosPerCPU converts MAYFLY_WORKER_CPUS into Docker's NanoCpus.
	nanosPerCPU = 1e9
	// DefaultPoolIdleTimeout is how long a warm runner may wait for a job before it is retired (decision 026).
	DefaultPoolIdleTimeout = 30 * time.Minute
	// DefaultLearnedQuiet is how long no new toolchain must be learned before the learned image is rebuilt (decision 036).
	DefaultLearnedQuiet = 5 * time.Minute
	// DefaultLearnedEvictAfter is how long a learned toolchain or action may go unused before it is dropped (decision 036).
	DefaultLearnedEvictAfter = 72 * time.Hour
	// DefaultLearnedMaxRepos is how many repositories keep a learned image before the least recently used is dropped (decision 042).
	DefaultLearnedMaxRepos = 10
	// repoSeparator splits MAYFLY_POOL_REPOS; ownerSeparator splits "owner/name".
	repoSeparator  = ","
	ownerSeparator = "/"
	// schemeHTTP, schemeHTTPS, urlPathSeparator and goproxySeparators validate the service URLs.
	schemeHTTP        = "http"
	schemeHTTPS       = "https"
	urlPathSeparator  = "/"
	goproxySeparators = ",|"
)

// maxHostTagLen keeps tagged runner names well under GitHub's 64-character limit.
const maxHostTagLen = 16

// hostTagEdges is the first and last character of a host tag, which cannot be dashes.
const hostTagEdges = 2

// hostTagPattern accepts MAYFLY_HOST_TAG values; the name also ends up in API paths and container labels.
var hostTagPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,` + strconv.Itoa(maxHostTagLen-hostTagEdges) + `}[a-z0-9])?$`)

// byteUnits are the size suffixes MAYFLY_WORKER_TMPFS_SIZE accepts.
var byteUnits = map[byte]int64{'k': kib, 'm': kib * kib, 'g': kib * kib * kib}

// kib is one binary kilobyte, the step between the size units.
const kib = 1024

// ProvisionerConfig holds the settings of the provisioner component.
type ProvisionerConfig struct {
	App           GitHubApp
	Docker        Docker
	WorkerImage   string
	WorkerNetwork string
	WorkerTimeout time.Duration
	Workers       int
	QueueSize     int
	// PoolRepos are the repositories that keep warm runners; empty disables the pool.
	PoolRepos []string
	PoolSize  int
	// PoolMax caps the warm runners alive per repository, idle and busy.
	PoolMax         int
	PoolIdleTimeout time.Duration
	// CacheURL is the cache server workers send actions/cache traffic to (decision 028); empty keeps GitHub's.
	CacheURL string
	// TmpfsBytes is the memory budget for the workers' tmpfs mounts (decisions 029 and 043); 0 keeps them on disk.
	TmpfsBytes int64
	// WorkerMemoryBytes, WorkerNanoCPUs and WorkerPids cap each worker (decision 032); a zero NanoCPUs leaves CPU uncapped.
	WorkerMemoryBytes int64
	WorkerNanoCPUs    int64
	WorkerPids        int
	// GoProxyURL and NPMRegistryURL are the package proxies workers download from (decision 030); empty keeps the public ones.
	GoProxyURL     string
	NPMRegistryURL string
	// PyPIIndexURL is the PyPI proxy pip and uv download from (decision 044); empty keeps the public index.
	PyPIIndexURL string
	// TrustedPublicRepos are public repositories served while they require approval for every outside
	// contributor's workflow (decision 035); every other public repository is refused.
	TrustedPublicRepos []string
	// HostTag marks this host in runner names, so a benchmark can spot jobs taken by another instance (decision 031).
	HostTag string
	// LearnedFile is where the toolchains jobs install are remembered (decision 036); empty turns learning off.
	LearnedFile string
	// LearnedQuiet is the wait after the last newly learned toolchain before the learned image is rebuilt; zero never rebuilds.
	LearnedQuiet time.Duration
	// LearnedEvictAfter is how long a learned toolchain or action may go unused before the next build drops it; zero keeps them.
	LearnedEvictAfter time.Duration
	// LearnedMaxRepos is how many repositories keep a learned image; beyond it the least recently used is dropped.
	LearnedMaxRepos int
}

// LoadProvisioner reads the provisioner settings through getenv and readFile, applying defaults
// and returning an error on missing or invalid values. version is the binary's release version,
// which picks the default worker image.
func LoadProvisioner(getenv func(string) string, readFile func(string) ([]byte, error), version string) (ProvisionerConfig, error) {
	app, err := LoadGitHubApp(getenv, readFile)
	if err != nil {
		return ProvisionerConfig{}, err
	}
	cfg := ProvisionerConfig{App: app, Docker: loadDocker(getenv), WorkerImage: DefaultWorkerImage(version)}

	if v := getenv("MAYFLY_WORKER_IMAGE"); v != "" {
		cfg.WorkerImage = v
	}
	cfg.WorkerNetwork = getenv("MAYFLY_WORKER_NETWORK")
	if cfg.WorkerTimeout, err = loadWorkerTimeout(getenv); err != nil {
		return ProvisionerConfig{}, err
	}
	if cfg.Workers, err = parsePositiveInt(getenv, "MAYFLY_WORKERS", DefaultWorkers); err != nil {
		return ProvisionerConfig{}, err
	}
	if cfg.QueueSize, err = parsePositiveInt(getenv, "MAYFLY_QUEUE_SIZE", DefaultQueueSize); err != nil {
		return ProvisionerConfig{}, err
	}
	if cfg.PoolRepos, err = parseRepos(getenv("MAYFLY_POOL_REPOS")); err != nil {
		return ProvisionerConfig{}, fmt.Errorf("MAYFLY_POOL_REPOS: %w", err)
	}
	if cfg.PoolSize, err = parsePositiveInt(getenv, "MAYFLY_POOL_SIZE", DefaultPoolSize); err != nil {
		return ProvisionerConfig{}, err
	}
	if cfg.PoolMax, err = parsePositiveInt(getenv, "MAYFLY_POOL_MAX", cfg.PoolSize*defaultPoolMaxFactor); err != nil {
		return ProvisionerConfig{}, err
	}
	if cfg.PoolMax < cfg.PoolSize {
		return ProvisionerConfig{}, fmt.Errorf("MAYFLY_POOL_MAX: must be at least MAYFLY_POOL_SIZE (%d), got %d", cfg.PoolSize, cfg.PoolMax)
	}
	if cfg.PoolIdleTimeout, err = loadPoolIdleTimeout(getenv); err != nil {
		return ProvisionerConfig{}, err
	}
	if cfg.PoolIdleTimeout >= cfg.WorkerTimeout {
		return ProvisionerConfig{}, fmt.Errorf("MAYFLY_POOL_IDLE_TIMEOUT: must be shorter than MAYFLY_WORKER_TIMEOUT (%s), got %s", cfg.WorkerTimeout, cfg.PoolIdleTimeout)
	}
	if cfg.CacheURL, err = parseServiceURL(getenv("MAYFLY_CACHE_URL")); err != nil {
		return ProvisionerConfig{}, fmt.Errorf("MAYFLY_CACHE_URL: %w", err)
	}
	if cfg.GoProxyURL, err = parseServiceURL(getenv("MAYFLY_GO_PROXY_URL")); err != nil {
		return ProvisionerConfig{}, fmt.Errorf("MAYFLY_GO_PROXY_URL: %w", err)
	}
	if cfg.NPMRegistryURL, err = parseServiceURL(getenv("MAYFLY_NPM_REGISTRY_URL")); err != nil {
		return ProvisionerConfig{}, fmt.Errorf("MAYFLY_NPM_REGISTRY_URL: %w", err)
	}
	if cfg.PyPIIndexURL, err = parseServiceURL(getenv("MAYFLY_PYPI_INDEX_URL")); err != nil {
		return ProvisionerConfig{}, fmt.Errorf("MAYFLY_PYPI_INDEX_URL: %w", err)
	}
	if cfg.WorkerMemoryBytes, err = parseByteSize(getenv("MAYFLY_WORKER_MEMORY")); err != nil {
		return ProvisionerConfig{}, fmt.Errorf("MAYFLY_WORKER_MEMORY: %w", err)
	}
	if cfg.WorkerMemoryBytes == 0 {
		cfg.WorkerMemoryBytes = DefaultWorkerMemory
	}
	if cfg.TmpfsBytes, err = parseTmpfsSize(getenv("MAYFLY_WORKER_TMPFS_SIZE"), cfg.WorkerMemoryBytes); err != nil {
		return ProvisionerConfig{}, fmt.Errorf("MAYFLY_WORKER_TMPFS_SIZE: %w", err)
	}
	// tmpfs pages count against the container's memory, so a budget that reaches the limit leaves the job nothing.
	if cfg.TmpfsBytes >= cfg.WorkerMemoryBytes {
		return ProvisionerConfig{}, fmt.Errorf("MAYFLY_WORKER_TMPFS_SIZE: must be below MAYFLY_WORKER_MEMORY (%d bytes), got %d", cfg.WorkerMemoryBytes, cfg.TmpfsBytes)
	}
	if cfg.WorkerNanoCPUs, err = parseCPUs(getenv("MAYFLY_WORKER_CPUS")); err != nil {
		return ProvisionerConfig{}, fmt.Errorf("MAYFLY_WORKER_CPUS: %w", err)
	}
	if cfg.WorkerPids, err = parsePositiveInt(getenv, "MAYFLY_WORKER_PIDS", DefaultWorkerPids); err != nil {
		return ProvisionerConfig{}, err
	}
	if cfg.TrustedPublicRepos, err = parseRepos(getenv("MAYFLY_TRUSTED_PUBLIC_REPOS")); err != nil {
		return ProvisionerConfig{}, fmt.Errorf("MAYFLY_TRUSTED_PUBLIC_REPOS: %w", err)
	}
	if cfg.HostTag, err = parseHostTag(getenv("MAYFLY_HOST_TAG")); err != nil {
		return ProvisionerConfig{}, fmt.Errorf("MAYFLY_HOST_TAG: %w", err)
	}
	cfg.LearnedFile = getenv("MAYFLY_LEARNED_FILE")
	if cfg.LearnedFile != "" && !filepath.IsAbs(cfg.LearnedFile) {
		return ProvisionerConfig{}, fmt.Errorf("MAYFLY_LEARNED_FILE: must be an absolute path, got %q", cfg.LearnedFile)
	}
	if cfg.LearnedQuiet, err = loadLearnedQuiet(getenv); err != nil {
		return ProvisionerConfig{}, err
	}
	if cfg.LearnedEvictAfter, err = loadLearnedEvictAfter(getenv); err != nil {
		return ProvisionerConfig{}, err
	}
	if cfg.LearnedMaxRepos, err = parsePositiveInt(getenv, "MAYFLY_LEARNED_MAX_REPOS", DefaultLearnedMaxRepos); err != nil {
		return ProvisionerConfig{}, err
	}
	return cfg, nil
}

// loadLearnedQuiet reads MAYFLY_LEARNED_QUIET: a positive duration, or 0 to learn without rebuilding the image.
func loadLearnedQuiet(getenv func(string) string) (time.Duration, error) {
	return parseDurationOrZero(getenv, "MAYFLY_LEARNED_QUIET", DefaultLearnedQuiet)
}

// loadLearnedEvictAfter reads MAYFLY_LEARNED_EVICT_AFTER: a positive duration, or 0 to never drop learned entries.
func loadLearnedEvictAfter(getenv func(string) string) (time.Duration, error) {
	return parseDurationOrZero(getenv, "MAYFLY_LEARNED_EVICT_AFTER", DefaultLearnedEvictAfter)
}

// parseDurationOrZero is parseDuration, except that the literal 0 is allowed and means "off".
func parseDurationOrZero(getenv func(string) string, env string, def time.Duration) (time.Duration, error) {
	if getenv(env) == "0" {
		return 0, nil
	}
	return parseDuration(getenv, env, def)
}

// parseHostTag checks that v is a short lowercase tag such as "azure". An empty v returns "".
func parseHostTag(v string) (string, error) {
	if v != "" && !hostTagPattern.MatchString(v) {
		return "", fmt.Errorf("must be 1-%d lowercase letters, digits or inner dashes, got %q", maxHostTagLen, v)
	}
	return v, nil
}

// parseTmpfsSize reads MAYFLY_WORKER_TMPFS_SIZE: empty gives the default budget, capped to a share of
// the worker's memory so a lowered limit still starts; "0" keeps workers on disk (decision 043).
func parseTmpfsSize(v string, memory int64) (int64, error) {
	switch v {
	case "":
		return min(DefaultWorkerTmpfs, memory/100*defaultTmpfsMemoryPercent), nil
	case tmpfsOff:
		return 0, nil
	}
	return parseByteSize(v)
}

// parseByteSize reads a positive size such as 1500m or 2g, with binary units (k, m, g) as Docker uses.
// An empty v returns 0.
func parseByteSize(v string) (int64, error) {
	if v == "" {
		return 0, nil
	}
	num, mult := strings.ToLower(v), int64(1)
	if unit, ok := byteUnits[num[len(num)-1]]; ok {
		num, mult = num[:len(num)-1], unit
	}
	n, err := strconv.ParseInt(num, 10, 64)
	if err != nil || n <= 0 || n > math.MaxInt64/mult {
		return 0, fmt.Errorf("must be a positive size such as 1500m or 2g, got %q", v)
	}
	return n * mult, nil
}

// parseCPUs reads a positive CPU count such as 1.5 and returns it in billionths of a CPU. An empty v returns 0.
func parseCPUs(v string) (int64, error) {
	if v == "" {
		return 0, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	nanos := math.Round(f * nanosPerCPU)
	if err != nil || math.IsNaN(f) || nanos < 1 || nanos > math.MaxInt64 {
		return 0, fmt.Errorf("must be a positive number of CPUs such as 1.5, got %q", v)
	}
	return int64(nanos), nil
}

// parseServiceURL checks that v is an absolute http(s) URL with no query, and returns it with
// a trailing slash. An empty v returns "".
func parseServiceURL(v string) (string, error) {
	if v == "" {
		return "", nil
	}
	u, err := url.Parse(v)
	if err != nil {
		return "", err
	}
	// GOPROXY reads commas and pipes as list separators, so one URL must not hold them.
	if (u.Scheme != schemeHTTP && u.Scheme != schemeHTTPS) || u.Host == "" || u.RawQuery != "" || u.Fragment != "" ||
		strings.ContainsAny(v, goproxySeparators) {
		return "", fmt.Errorf("must be an http(s) URL with a host and no query, got %q", v)
	}
	// actions/cache joins paths onto it and the cache server requires the slash; Go and npm accept it.
	if !strings.HasSuffix(v, urlPathSeparator) {
		v += urlPathSeparator
	}
	return v, nil
}

// parseRepos splits a comma-separated list of "owner/name" repositories, dropping duplicates.
// An empty v returns nil.
func parseRepos(v string) ([]string, error) {
	if v == "" {
		return nil, nil
	}
	var repos []string
	seen := map[string]bool{}
	for _, p := range strings.Split(v, repoSeparator) {
		p = strings.TrimSpace(p)
		owner, name, ok := strings.Cut(p, ownerSeparator)
		if !ok || owner == "" || name == "" || strings.Contains(name, ownerSeparator) {
			return nil, fmt.Errorf("%q is not owner/name", p)
		}
		// GitHub repository names are case-insensitive.
		if key := strings.ToLower(p); !seen[key] {
			seen[key] = true
			repos = append(repos, p)
		}
	}
	return repos, nil
}

// parseDuration reads a positive duration from env, or returns def when it is unset.
func parseDuration(getenv func(string) string, env string, def time.Duration) (time.Duration, error) {
	v := getenv(env)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", env, err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("%s: must be positive, got %s", env, d)
	}
	return d, nil
}

// parsePositiveInt reads a positive integer from env, or returns def when it is unset.
func parsePositiveInt(getenv func(string) string, env string, def int) (int, error) {
	v := getenv(env)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s: must be a positive integer, got %q", env, v)
	}
	return n, nil
}
