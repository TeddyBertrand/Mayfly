// Reads the apt packages a job installed on purpose from apt's history log (decision 036).

package learn

import (
	"regexp"
	"strings"
	"time"
)

const (
	// aptHistoryPath is where apt-get records each run, with the packages it installed.
	aptHistoryPath = "/var/log/apt/history.log"
	// maxHistoryBytes bounds the history log read from a worker; a log past it teaches nothing.
	maxHistoryBytes = 4 << 20
	// maxPackages bounds the learned packages: each is a download and an install in the image build.
	maxPackages = 100
	// maxPackagesPerJob bounds how many packages one job can teach, since the job chooses the log.
	maxPackagesPerJob = 50

	// aptTimeLayout is the format of the Start-Date line, in the worker's time zone (UTC in the runner image).
	aptTimeLayout = "2006-01-02  15:04:05"
	// Field prefixes of an apt history block.
	aptStartPrefix   = "Start-Date: "
	aptInstallPrefix = "Install: "
	// aptAutomatic marks a dependency inside the parentheses after a package.
	aptAutomatic = "automatic"
	// aptArchSep separates a package name from its architecture in the log.
	aptArchSep = ":"
	// aptBlockSep splits the log into one block per apt run.
	aptBlockSep = "\n\n"
)

var (
	// packagePattern accepts Debian package names only. It keeps shell syntax out of the image build.
	packagePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]{1,99}$`)
	// installedPattern matches one "name:arch (version, flags)" item of an Install line.
	installedPattern = regexp.MustCompile(`([^\s,()]+) \(([^)]*)\)`)
)

// parseAptHistory returns the packages an apt run installed explicitly after since, in log order.
// A package installed only as a dependency is left out: apt installs it again with its parent.
// The log was written by the job, so every name is checked against packagePattern.
func parseAptHistory(log []byte, since time.Time) []string {
	since = since.UTC().Truncate(time.Second)
	var names []string
	seen := map[string]bool{}
	for _, block := range strings.Split(string(log), aptBlockSep) {
		var start time.Time
		var installs string
		for _, line := range strings.Split(block, "\n") {
			if v, ok := strings.CutPrefix(line, aptStartPrefix); ok {
				start, _ = time.ParseInLocation(aptTimeLayout, strings.TrimSpace(v), time.UTC)
			} else if v, ok := strings.CutPrefix(line, aptInstallPrefix); ok {
				installs = v
			}
		}
		if start.IsZero() || start.Before(since) {
			continue
		}
		for _, m := range installedPattern.FindAllStringSubmatch(installs, -1) {
			name, _, _ := strings.Cut(m[1], aptArchSep)
			if automatic(m[2]) || !packagePattern.MatchString(name) || seen[name] {
				continue
			}
			seen[name] = true
			names = append(names, name)
		}
	}
	return names
}

// automatic reports whether the parenthesised part of an Install item says apt added the package as a dependency.
func automatic(detail string) bool {
	for _, f := range strings.Split(detail, ",") {
		if strings.TrimSpace(f) == aptAutomatic {
			return true
		}
	}
	return false
}
