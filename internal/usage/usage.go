package usage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

const (
	// DefaultInterval is how often a task's CPU and memory use is sampled
	DefaultInterval = 15 * time.Second

	// defaultCgroupDir is where a container with its own cgroup namespace, as Docker
	// gives it by default on cgroup v2, sees its own cgroup
	defaultCgroupDir = "/sys/fs/cgroup"

	// earlyCheckInterval is how often a task's memory is checked for an early report,
	// more often than it's sampled, to catch a quick climb
	earlyCheckInterval = time.Second

	// earlyReportCooldown is the least time between early reports
	earlyReportCooldown = 5 * time.Minute

	// nearMemoryLimit is the share of its memory limit a task uses when it may soon run
	// out of memory
	nearMemoryLimit = 0.9

	// memoryStalled is the percentage of the last 10 seconds that some of a task's
	// processes stalled waiting for memory when it may soon run out of memory
	memoryStalled = 10

	// hostMemoryPressure is the host's memory pressure stall information, from Linux 4.20
	hostMemoryPressure = "/proc/pressure/memory"
)

// Usage is a task's resource use, and the limits it ran under
type Usage struct {
	// CPU is the cores in use in each sample
	CPU              []float64 `json:"cpu"`
	MemoryBytes      []uint64  `json:"memory_bytes"`
	NetworkBytesRx   uint64    `json:"network_bytes_rx"`
	NetworkBytesTx   uint64    `json:"network_bytes_tx"`
	CPUCount         float64   `json:"cpu_count"`
	MemoryLimitBytes uint64    `json:"memory_limit_bytes"`
	// Scope is what the use covers, such as a container or its host
	Scope string `json:"scope"`
}

// sampler returns the cores in use since its last call, and the memory in use
type sampler func(ctx context.Context) (cores float64, memory uint64, err error)

// Collector samples the CPU and memory use of the container the process runs in, and
// counts its network bytes, from Start until Stop, and then reports them. The limits are
// the container's, or the host's where the container has none.
type Collector struct {
	interval    time.Duration
	report      func(context.Context, Usage) error
	cgroupDir   string
	scope       string
	host        bool
	everySample bool
	peakMemory  bool
	memoryLimit uint64
	early       func(context.Context, Usage) error

	cancel context.CancelFunc
	done   chan error
}

// An Option changes what a Collector samples, or when it reports
type Option func(*Collector)

// WithCgroup samples the cgroup v2 in dir, such as a pod's, rather than the process's own
func WithCgroup(dir string) Option {
	return func(c *Collector) { c.cgroupDir = dir }
}

// WithScope is the scope of the container's use, rather than container
func WithScope(scope string) Option {
	return func(c *Collector) { c.scope = scope }
}

// WithHost samples the host outside a container, with scope host. Otherwise, outside a
// container, the report has the host's capacity and no samples.
func WithHost() Option {
	return func(c *Collector) { c.host = true }
}

// WithReportEverySample also reports the use so far once the limits are read and after
// every sample
func WithReportEverySample() Option {
	return func(c *Collector) { c.everySample = true }
}

// WithPeakMemory takes the container's peak memory for a task's only sample, where the
// container lives only as long as the task, such as a pod's
func WithPeakMemory() Option {
	return func(c *Collector) { c.peakMemory = true }
}

// WithMemoryLimit caps the memory limit at memory, for a limit the container can't see in
// its cgroup. Zero leaves the limit as it is.
func WithMemoryLimit(memory uint64) Option {
	return func(c *Collector) { c.memoryLimit = memory }
}

// WithEarlyReport also calls report with the use so far when the task may soon run out of
// memory, so a task killed for it still has its use. It checks every earlyCheckInterval
// from the first sample, with at least earlyReportCooldown between reports, and its error
// doesn't stop the collection.
func WithEarlyReport(report func(context.Context, Usage) error) Option {
	return func(c *Collector) { c.early = report }
}

func NewCollector(interval time.Duration, report func(context.Context, Usage) error, opts ...Option) *Collector {
	c := &Collector{interval: interval, report: report, cgroupDir: defaultCgroupDir, scope: "container"}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

func (c *Collector) Start(ctx context.Context) {
	collectCtx, cancel := context.WithCancel(ctx)
	c.cancel = cancel
	c.done = make(chan error, 1)
	go func() {
		c.done <- c.collect(collectCtx)
	}()
}

// Stop stops the collection and waits for its report, and returns any error collecting
// or reporting
func (c *Collector) Stop() error {
	c.cancel()
	return <-c.done
}

//nolint:gocyclo // a sampling loop, with its reports
func (c *Collector) collect(ctx context.Context) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic collecting the resource usage: %v", r)
		}
	}()

	u, sample, err := c.newUsage(ctx)
	if err != nil {
		return err
	}
	start := time.Now()
	onHost := u.Scope == "host"
	startRx, startTx, err := networkBytes(ctx, onHost)
	if err != nil {
		return err
	}
	report := func(ctx context.Context, send func(context.Context, Usage) error) error {
		rx, tx, err := networkSince(ctx, onHost, startRx, startTx)
		if err != nil {
			return err
		}
		u.NetworkBytesRx, u.NetworkBytesTx = rx, tx
		return send(ctx, u)
	}
	var earlyAt time.Time

	if c.everySample {
		if err := report(ctx, c.report); err != nil {
			return err
		}
	}

	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()
	check := time.NewTicker(earlyCheckInterval)
	defer check.Stop()
	for {
		select {
		case <-check.C:
			if c.early != nil && len(u.MemoryBytes) > 0 &&
				time.Since(earlyAt) >= earlyReportCooldown && c.nearOOM(ctx, u) {
				// The report at Stop still follows
				_ = report(ctx, c.early)
				earlyAt = time.Now()
			}

		case <-ticker.C:
			if sample == nil {
				continue
			}
			cores, memory, err := sample(ctx)
			if err != nil {
				return err
			}
			u.CPU = append(u.CPU, cores)
			u.MemoryBytes = append(u.MemoryBytes, memory)
			if c.everySample {
				if err := report(ctx, c.report); err != nil {
					return err
				}
			}

		case <-ctx.Done():
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			if err := c.sampleShortTask(ctx, &u, sample, start); err != nil {
				return err
			}
			return report(ctx, c.report)
		}
	}
}

// sampleShortTask samples a task shorter than one interval once, over its whole run. A
// task that ends almost at once has no samples, as one would be noise.
func (c *Collector) sampleShortTask(ctx context.Context, u *Usage, sample sampler, start time.Time) error {
	if sample == nil || len(u.CPU) > 0 || time.Since(start) < 100*time.Millisecond {
		return nil
	}
	cores, memory, err := sample(ctx)
	if err != nil {
		return err
	}
	if c.peakMemory {
		// The memory in use, where the container has no peak
		if peak, err := containerPeakMemory(c.cgroupDir); err == nil {
			memory = peak
		}
	}
	u.CPU = append(u.CPU, cores)
	u.MemoryBytes = append(u.MemoryBytes, memory)
	return nil
}

// newUsage returns the use's limits and scope, and the sampler of what it covers, which
// is nil outside a container without WithHost
func (c *Collector) newUsage(ctx context.Context) (Usage, sampler, error) {
	cpus, memory, err := hostCapacity(ctx)
	if err != nil {
		return Usage{}, nil, err
	}
	if c.memoryLimit > 0 {
		memory = min(memory, c.memoryLimit)
	}
	// Empty rather than null, for a task with no samples
	u := Usage{CPU: []float64{}, MemoryBytes: []uint64{}, CPUCount: cpus, MemoryLimitBytes: memory, Scope: c.scope}

	cpus, memory, err = containerLimits(c.cgroupDir, cpus, memory)
	switch {
	case errors.Is(err, fs.ErrNotExist) && c.host:
		u.Scope = "host"
		sample, err := hostSampler(ctx)
		return u, sample, err
	case errors.Is(err, fs.ErrNotExist):
		return u, nil, nil
	case err != nil:
		return u, nil, err
	}
	u.CPUCount, u.MemoryLimitBytes = cpus, memory
	sample, err := containerSampler(c.cgroupDir)
	return u, sample, err
}

// networkSince returns the bytes received and sent since startRx and startTx
func networkSince(ctx context.Context, onHost bool, startRx, startTx uint64) (rx, tx uint64, err error) {
	rx, tx, err = networkBytes(ctx, onHost)
	if err != nil {
		return 0, 0, err
	}
	// A counter goes backwards when an interface resets
	return max(rx, startRx) - startRx, max(tx, startTx) - startTx, nil
}

// nearOOM reports whether the task may soon run out of memory, as its memory in use
// nears its limit, or its pressure stall information says some of its processes stall
// waiting for memory. Windows, macOS and some Linux kernels have no pressure stall
// information.
func (c *Collector) nearOOM(ctx context.Context, u Usage) bool {
	var memory uint64
	var err error
	pressure := filepath.Join(c.cgroupDir, "memory.pressure")
	if u.Scope == "host" {
		memory, err = hostMemory(ctx)
		pressure = hostMemoryPressure
	} else {
		memory, err = containerMemory(c.cgroupDir)
	}
	if err == nil && float64(memory) >= nearMemoryLimit*float64(u.MemoryLimitBytes) {
		return true
	}
	content, err := os.ReadFile(pressure) //#nosec:G304 // a cgroup's or the host's own file
	if err != nil {
		return false
	}
	var stalled float64
	if _, err := fmt.Sscanf(string(content), "some avg10=%f", &stalled); err != nil {
		return false
	}
	return stalled >= memoryStalled
}
