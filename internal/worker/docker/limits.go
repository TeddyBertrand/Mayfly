// Resource limits and the reduced capability set of one worker container (decision 032).

package docker

// capDropAll removes every capability before workerCaps adds back the ones jobs need (decision 032).
const capDropAll = "ALL"

// workerCaps are the capabilities a worker keeps: enough for sudo, apt-get, chown and killing its own
// processes. Docker's other defaults are dropped, NET_RAW above all, which allows raw packets and ARP
// spoofing of other workers on the bridge.
var workerCaps = []string{"CHOWN", "DAC_OVERRIDE", "FOWNER", "SETUID", "SETGID", "KILL", "AUDIT_WRITE"}

// Limits caps the resources of one worker container (decision 032). A zero field leaves that resource unlimited.
type Limits struct {
	// MemoryBytes caps the container's memory, tmpfs included; swap is turned off at the same value.
	MemoryBytes int64
	// NanoCPUs caps CPU time in billionths of a CPU, e.g. 1.5e9 for one and a half.
	NanoCPUs int64
	// Pids caps how many processes and threads the container may run at once.
	Pids int64
}

// applyLimits sets limits and the reduced capability set on cs.
func applyLimits(cs *containerSpec, limits Limits) {
	hc := &cs.HostConfig
	hc.Memory = limits.MemoryBytes
	// MemorySwap equal to Memory means no swap: a runaway job is OOM-killed instead of thrashing the host.
	hc.MemorySwap = limits.MemoryBytes
	hc.NanoCpus = limits.NanoCPUs
	hc.PidsLimit = limits.Pids
	hc.CapDrop = []string{capDropAll}
	hc.CapAdd = workerCaps
}
