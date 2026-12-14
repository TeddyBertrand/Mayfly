// Renders the Dockerfile of the learned worker image from validated downloads (decision 036).

package learn

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/TeddyBertrand/Mayfly/internal/learn/source"
)

const (
	// runnerUser owns the tool cache in the worker image, so setup-* actions can add versions next to the baked ones.
	runnerUser = "runner"
	// labelBase and labelToolchains record what the image was built from, readable with docker inspect.
	labelRepo       = "io.mayfly.worker.learned-repo"
	labelBase       = "io.mayfly.worker.learned-base"
	labelToolchains = "io.mayfly.worker.learned-toolchains"
	labelPackages   = "io.mayfly.worker.learned-packages"
	labelActions    = "io.mayfly.worker.learned-actions"
	// actionArchiveCache is the folder the runner reads action archives from; the worker image sets
	// ACTIONS_RUNNER_ACTION_ARCHIVE_CACHE to it. An archive is <owner>_<repo>/<sha>.tar.gz.
	actionArchiveCache = "/opt/actionarchivecache"
)

var (
	// imagePattern limits the base image reference to characters a Dockerfile FROM line cannot misread.
	imagePattern = regexp.MustCompile(`^[A-Za-z0-9._:/@-]{1,255}$`)
	// urlPattern limits a download URL to characters that stay one word inside a shell command.
	urlPattern = regexp.MustCompile(`^https://[A-Za-z0-9._~/+-]{1,300}$`)
	// shaPattern is a lowercase hex sha256.
	shaPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// shaCommitPattern is a lowercase hex git commit SHA.
	shaCommitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// allowedBases are the only places each tool may be downloaded from, so a bad lookup cannot point elsewhere.
var allowedBases = map[string]string{
	toolGo:     source.GoDownloadBase,
	toolNode:   source.NodeDownloadBase,
	toolPython: source.PythonDownloadBase,
}

// renderDockerfile returns the Dockerfile that adds downloads to the image base for repo, one layer per
// toolchain, then one layer for the apt packages, then one layer per action. Layers come in a fixed order, so
// repositories that learned the same first toolchains share those layers. It refuses any value that is not
// strictly shaped, because the Dockerfile is a shell script in disguise.
func renderDockerfile(base, repo string, downloads []Download, packages []string, actions []ActionDownload) (string, error) {
	if !imagePattern.MatchString(base) {
		return "", fmt.Errorf("render learned image: base image %q is not a plain reference", base)
	}
	if key, ok := repoKey(repo); !ok || key != repo {
		return "", fmt.Errorf("render learned image: repository %q is not a lowercase owner/name", repo)
	}
	sorted := slices.Clone(downloads)
	sortDownloads(sorted)
	var b strings.Builder
	fmt.Fprintf(&b, "FROM %s\nUSER root\n", base)
	for _, d := range sorted {
		run, err := renderInstall(d)
		if err != nil {
			return "", err
		}
		b.WriteString(run)
	}
	sortedPackages := slices.Clone(packages)
	slices.Sort(sortedPackages)
	sortedPackages = slices.Compact(sortedPackages)
	if len(sortedPackages) > 0 {
		run, err := renderPackages(sortedPackages)
		if err != nil {
			return "", err
		}
		b.WriteString(run)
	}
	sortedActions := slices.Clone(actions)
	slices.SortFunc(sortedActions, func(a, b ActionDownload) int { return strings.Compare(a.String(), b.String()) })
	for _, a := range sortedActions {
		run, err := renderAction(a)
		if err != nil {
			return "", err
		}
		b.WriteString(run)
	}
	fmt.Fprintf(&b, "USER %s\nLABEL %s=%q %s=%q %s=%q %s=%q %s=%q\n", runnerUser, labelBase, base,
		labelToolchains, toolchainList(sorted), labelPackages, strings.Join(sortedPackages, ","),
		labelActions, actionList(sortedActions), labelRepo, repo)
	return b.String(), nil
}

// renderAction returns the RUN instruction that puts one action's archive in the runner's archive cache.
// A failed download, such as a repository that turned private since it was resolved, leaves that action out.
func renderAction(a ActionDownload) (string, error) {
	if !a.valid() || !shaCommitPattern.MatchString(a.SHA) || a.URL != source.ArchiveURL(a.Owner, a.Repo, a.SHA) {
		return "", fmt.Errorf("render learned image: %s is not a public action pinned to a commit", a)
	}
	dir := actionArchiveCache + "/" + a.Owner + "_" + a.Repo
	file := dir + "/" + a.SHA + ".tar.gz"
	return fmt.Sprintf("RUN set -eu; mkdir -p %[1]s; if curl -fsSL -o %[2]s %[3]s; then :; else rm -f %[2]s; echo \"skipping %[4]s: download failed\"; fi\n",
		dir, file, a.URL, a.String()), nil
}

// actionList joins the actions' names with commas, for the image label.
func actionList(as []ActionDownload) string {
	names := make([]string, 0, len(as))
	for _, a := range as {
		names = append(names, a.String())
	}
	return strings.Join(names, ",")
}

// renderPackages returns the RUN instruction that installs the packages found in the base image's apt sources.
// A package those sources do not carry, such as one from a repository a job added, is left out, and apt
// verifies the signatures of the ones it installs.
func renderPackages(packages []string) (string, error) {
	for _, p := range packages {
		if !packagePattern.MatchString(p) {
			return "", fmt.Errorf("render learned image: %q is not a package name", p)
		}
	}
	return fmt.Sprintf("RUN set -eu; apt-get update; list=\"\"; for p in %s; do "+
		"if apt-cache show \"$p\" >/dev/null 2>&1; then list=\"$list $p\"; else echo \"skipping $p: not in the base image's apt sources\"; fi; done; "+
		"if [ -n \"$list\" ]; then apt-get install -y --no-install-recommends $list; fi; rm -rf /var/lib/apt/lists/*\n",
		strings.Join(packages, " ")), nil
}

// renderInstall returns the RUN instruction that installs one download into the tool cache.
func renderInstall(d Download) (string, error) {
	if err := validateDownload(d); err != nil {
		return "", err
	}
	toolDir := toolCacheDir + d.Tool
	versionDir := toolDir + "/" + d.Version
	chown := fmt.Sprintf("chown -R %[1]s:%[1]s %[2]s; chown %[1]s:%[1]s %[3]s", runnerUser, versionDir, toolDir)
	if d.Tool == toolPython {
		// The archive's setup.sh lays out the tool cache and writes the .complete marker itself.
		return fmt.Sprintf("RUN set -eu; mkdir -p /tmp/py; cd /tmp/py; curl -fsSL -o py.tar.gz %s; tar -xzf py.tar.gz; "+
			"AGENT_TOOLSDIRECTORY=%s bash ./setup.sh; cd /; rm -rf /tmp/py; %s\n",
			d.URL, strings.TrimSuffix(toolCacheDir, "/"), chown), nil
	}
	archDir := versionDir + "/" + d.Arch
	return fmt.Sprintf("RUN set -eu; mkdir -p %[1]s; curl -fsSL -o /tmp/dl.tar.gz %[2]s; "+
		"echo \"%[3]s  /tmp/dl.tar.gz\" | sha256sum -c -; tar -xzf /tmp/dl.tar.gz -C %[1]s --strip-components=1; "+
		"rm /tmp/dl.tar.gz; touch %[1]s%[4]s; %[5]s\n",
		archDir, d.URL, d.SHA256, markerSuffix, chown), nil
}

// validateDownload checks every value that reaches the Dockerfile.
func validateDownload(d Download) error {
	if !d.supported() {
		return fmt.Errorf("render learned image: %s is not a supported toolchain", d)
	}
	if !urlPattern.MatchString(d.URL) || !strings.HasPrefix(d.URL, allowedBases[d.Tool]) {
		return fmt.Errorf("render learned image: %s has a download URL outside %s", d, allowedBases[d.Tool])
	}
	switch {
	case d.Tool == toolPython && d.SHA256 != "":
		return errors.New("render learned image: Python builds have no published checksum to verify")
	case d.Tool != toolPython && !shaPattern.MatchString(d.SHA256):
		return fmt.Errorf("render learned image: %s has no valid sha256", d)
	}
	return nil
}

// sortDownloads orders downloads by tool, version and architecture, so the same set always renders the same.
func sortDownloads(ds []Download) {
	slices.SortFunc(ds, func(a, b Download) int {
		return strings.Compare(a.String(), b.String())
	})
}

// toolchainList joins the downloads' names with commas, for the image label.
func toolchainList(ds []Download) string {
	names := make([]string, 0, len(ds))
	for _, d := range ds {
		names = append(names, d.String())
	}
	return strings.Join(names, ",")
}
