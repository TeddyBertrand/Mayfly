// Bursts of identical jobs: their times and what Mayfly did to serve them.

package benchui

import (
	"bufio"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/bench"
)

const (
	// metricPoolRequests counts warm-pool claims by result; it exists from Mayfly 0.3.9.
	metricPoolRequests = "mayfly_pool_requests_total"
	// metricColdBoots counts the jobs that waited for a worker to boot; a warm runner taking a job is not counted.
	metricColdBoots = "mayfly_worker_boot_seconds_count"
	// resultHit and missPrefix are the values of the result label on metricPoolRequests.
	resultHit  = `result="hit"`
	missPrefix = `result="miss`
	// burstsSuffix replaces ".csv" in the name of a run's burst file.
	burstsSuffix = ".bursts.csv"
	// memoryEvery is how often worker memory is sampled during a burst.
	memoryEvery = 2 * time.Second
	// unknown marks a count that could not be read, e.g. a release without the metric.
	unknown = -1
	// megabyte converts bytes for the page and the burst file.
	megabyte = 1 << 20
)

// burstHeader is the header of a run's burst file; Burst.row follows its order.
var burstHeader = []string{
	"workflow", "runner", "iteration", "warmup", "size", "succeeded", "queue_mean_s", "queue_max_s", "total_max_s",
	"pool_hits", "pool_misses", "cold_boots", "peak_memory_mb",
}

// Burst is what one burst of identical jobs measured: their times, and for Mayfly what it did to serve them.
type Burst struct {
	bench.Item
	Size      int
	Succeeded int
	MeanQueue time.Duration
	MaxQueue  time.Duration
	MaxTotal  time.Duration
	// Hits, Misses and ColdBoots are unknown (-1) for other runners and for releases without the metric.
	Hits      int
	Misses    int
	ColdBoots int
	// PeakMemory is the most memory all workers used together, in bytes; 0 when it was not sampled.
	PeakMemory uint64
}

// PeakMB returns PeakMemory in whole megabytes for the page.
func (b Burst) PeakMB() uint64 {
	return b.PeakMemory / megabyte
}

// row renders b in burstHeader order, unknown values as empty cells.
func (b Burst) row() []string {
	secs := func(d time.Duration) string { return strconv.FormatInt(int64(d/time.Second), 10) }
	count := func(n int) string {
		if n == unknown {
			return ""
		}
		return strconv.Itoa(n)
	}
	mem := ""
	if b.PeakMemory > 0 {
		mem = strconv.FormatUint(b.PeakMB(), 10)
	}
	return []string{
		b.Workflow, b.Runner, strconv.Itoa(b.Iteration), strconv.FormatBool(b.Warmup), strconv.Itoa(b.Size),
		strconv.Itoa(b.Succeeded), secs(b.MeanQueue), secs(b.MaxQueue), secs(b.MaxTotal),
		count(b.Hits), count(b.Misses), count(b.ColdBoots), mem,
	}
}

// newBurst summarises the records of one burst of it; Mayfly's counts start unknown.
func newBurst(it bench.Item, recs []bench.Record) Burst {
	b := Burst{Item: it, Size: len(recs), Hits: unknown, Misses: unknown, ColdBoots: unknown}
	var sum time.Duration
	for _, r := range recs {
		if r.Conclusion != bench.ConclusionSuccess {
			continue
		}
		b.Succeeded++
		sum += r.Queue
		b.MaxQueue, b.MaxTotal = max(b.MaxQueue, r.Queue), max(b.MaxTotal, r.Total)
	}
	if b.Succeeded > 0 {
		b.MeanQueue = sum / time.Duration(b.Succeeded)
	}
	return b
}

// Probe reads what Mayfly did during a burst: its /metrics before and after, and its workers' memory in between.
type Probe struct {
	// MetricsURL is Mayfly's ops /metrics, reachable on the Compose network.
	MetricsURL string
	// Memory returns the memory all running workers use; docker.Control.WorkersMemory in production, nil
	// without Docker access.
	Memory func(ctx context.Context) (uint64, error)
	Client *http.Client
	// Every is how often Memory is sampled; zero means memoryEvery.
	Every time.Duration
}

// counts is a reading of the counters a burst compares; a field is unknown (-1) when its metric is missing.
type counts struct {
	hits, misses, coldBoots int
}

// read fetches /metrics and sums the pool and boot counters; an unreachable Mayfly reads as all unknown.
func (p *Probe) read(ctx context.Context) counts {
	c := counts{unknown, unknown, unknown}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.MetricsURL, nil)
	if err != nil {
		return c
	}
	resp, err := p.Client.Do(req)
	if err != nil {
		return c
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return c
	}
	return parseCounts(resp.Body)
}

// parseCounts sums the pool hits, pool misses and cold boots in a Prometheus text exposition.
func parseCounts(r io.Reader) counts {
	c := counts{unknown, unknown, unknown}
	add := func(n *int, v int) { *n = max(*n, 0) + v }
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		cut := strings.LastIndexByte(line, ' ')
		if cut < 0 {
			continue
		}
		v, err := strconv.ParseFloat(line[cut+1:], 64)
		if err != nil {
			continue
		}
		series := line[:cut]
		name, labels, _ := strings.Cut(series, "{")
		switch name {
		case metricColdBoots:
			add(&c.coldBoots, int(v))
		case metricPoolRequests:
			// Any series means the release has the metric, so both counts start at zero.
			add(&c.hits, 0)
			add(&c.misses, 0)
			if strings.Contains(labels, resultHit) {
				add(&c.hits, int(v))
			} else if strings.Contains(labels, missPrefix) {
				add(&c.misses, int(v))
			}
		}
	}
	return c
}

// delta returns after minus before, unknown when either side is.
func delta(before, after int) int {
	if before == unknown || after == unknown {
		return unknown
	}
	return after - before
}

// Watch reads the counters and starts sampling memory; the function it returns stops sampling and fills b
// with what changed. Memory errors only leave PeakMemory at zero.
func (p *Probe) Watch(ctx context.Context) func(b *Burst) {
	before := p.read(ctx)
	every := p.Every
	if every == 0 {
		every = memoryEvery
	}
	var (
		mu   sync.Mutex
		peak uint64
		wg   sync.WaitGroup
	)
	sctx, stop := context.WithCancel(ctx)
	sample := func() {
		if p.Memory == nil {
			return
		}
		mctx, cancel := context.WithTimeout(sctx, probeTimeout)
		defer cancel()
		if m, err := p.Memory(mctx); err == nil {
			mu.Lock()
			peak = max(peak, m)
			mu.Unlock()
		}
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			sample()
			select {
			case <-sctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	return func(b *Burst) {
		stop()
		wg.Wait()
		after := p.read(context.WithoutCancel(ctx))
		b.Hits, b.Misses = delta(before.hits, after.hits), delta(before.misses, after.misses)
		b.ColdBoots = delta(before.coldBoots, after.coldBoots)
		mu.Lock()
		b.PeakMemory = peak
		mu.Unlock()
	}
}

// burstWriter writes a run's bursts as CSV, flushing each row like bench.Writer.
type burstWriter struct {
	w *csv.Writer
}

// newBurstWriter writes the burst header to w.
func newBurstWriter(w io.Writer) (*burstWriter, error) {
	cw := csv.NewWriter(w)
	if err := cw.Write(burstHeader); err != nil {
		return nil, err
	}
	cw.Flush()
	return &burstWriter{w: cw}, cw.Error()
}

// write appends b and flushes it.
func (w *burstWriter) write(b Burst) error {
	if err := w.w.Write(b.row()); err != nil {
		return fmt.Errorf("write burst: %w", err)
	}
	w.w.Flush()
	return w.w.Error()
}

// BurstsFile returns the name of the burst file that goes with a run's CSV.
func BurstsFile(csvName string) string {
	return strings.TrimSuffix(csvName, csvExt) + burstsSuffix
}
