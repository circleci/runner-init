package usage

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/synctest"
	"time"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

func TestCollector(t *testing.T) {
	hostCPUs, hostMemory, err := hostCapacity(t.Context())
	assert.NilError(t, err)
	cgroupFiles := map[string]string{
		"cpu.max":        "50000 100000",
		"memory.max":     "1073741824",
		"cpu.stat":       "usage_usec 1000000\n",
		"memory.current": "300000000\n",
		"memory.stat":    "inactive_file 100000000\n",
	}

	tests := []struct {
		name        string
		cgroupFiles map[string]string
		opts        []Option

		want Usage
	}{
		{
			name: "the host's capacity outside a container",
			want: Usage{CPUCount: hostCPUs, MemoryLimitBytes: hostMemory, Scope: "container"},
		},
		{
			name: "the host's outside a container with the host",
			opts: []Option{WithHost()},
			want: Usage{CPUCount: hostCPUs, MemoryLimitBytes: hostMemory, Scope: "host"},
		},
		{
			name: "the host's capacity under a memory limit",
			opts: []Option{WithMemoryLimit(268435456)},
			want: Usage{CPUCount: hostCPUs, MemoryLimitBytes: 268435456, Scope: "container"},
		},
		{
			name: "the host's capacity with a zero memory limit",
			opts: []Option{WithMemoryLimit(0)},
			want: Usage{CPUCount: hostCPUs, MemoryLimitBytes: hostMemory, Scope: "container"},
		},
		{
			name:        "the container's in one",
			cgroupFiles: cgroupFiles,
			opts:        []Option{WithHost()},
			want:        Usage{CPUCount: 0.5, MemoryLimitBytes: 1073741824, Scope: "container"},
		},
		{
			name:        "the container's with a scope",
			cgroupFiles: cgroupFiles,
			opts:        []Option{WithScope("pod")},
			want:        Usage{CPUCount: 0.5, MemoryLimitBytes: 1073741824, Scope: "pod"},
		},
		{
			name:        "the container's under a memory limit",
			cgroupFiles: cgroupFiles,
			opts:        []Option{WithMemoryLimit(268435456)},
			want:        Usage{CPUCount: 0.5, MemoryLimitBytes: 268435456, Scope: "container"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.cgroupFiles != nil && runtime.GOOS == "windows" {
				t.Skip("a Windows container's limits come from its job object")
			}
			dir := t.TempDir()
			writeFiles(t, dir, tt.cgroupFiles)
			var reports []Usage
			c := NewCollector(time.Hour, func(_ context.Context, u Usage) error {
				reports = append(reports, u)
				return nil
			}, append(tt.opts, WithCgroup(dir))...)

			c.Start(t.Context())
			err := c.Stop()
			assert.NilError(t, err)

			assert.Assert(t, cmp.Len(reports, 1))
			got := reports[0]
			assert.Check(t, got.CPU != nil, "samples are empty rather than null")
			assert.Check(t, got.MemoryBytes != nil)
			assert.Check(t, cmp.Equal(got.CPUCount, tt.want.CPUCount))
			assert.Check(t, cmp.Equal(got.MemoryLimitBytes, tt.want.MemoryLimitBytes))
			assert.Check(t, cmp.Equal(got.Scope, tt.want.Scope))
		})
	}
}

func TestCollector_shortTask(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a Windows container's use comes from its job object")
	}
	cgroupFiles := map[string]string{
		"cpu.max":        "max 100000",
		"memory.max":     "max",
		"cpu.stat":       "usage_usec 1000000\n",
		"memory.current": "300000000\n",
		"memory.stat":    "inactive_file 100000000\n",
	}

	tests := []struct {
		name       string
		memoryPeak string
		opts       []Option

		wantMemory uint64
	}{
		{
			name:       "the memory in use",
			memoryPeak: "400000000\n",
			wantMemory: 200000000,
		},
		{
			name:       "the peak memory",
			memoryPeak: "400000000\n",
			opts:       []Option{WithPeakMemory()},
			wantMemory: 400000000,
		},
		{
			name:       "the memory in use without a peak",
			opts:       []Option{WithPeakMemory()},
			wantMemory: 200000000,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				writeFiles(t, dir, cgroupFiles)
				if tt.memoryPeak != "" {
					writeFiles(t, dir, map[string]string{"memory.peak": tt.memoryPeak})
				}
				var reports []Usage
				c := NewCollector(DefaultInterval, func(_ context.Context, u Usage) error {
					reports = append(reports, u)
					return nil
				}, append(tt.opts, WithCgroup(dir))...)

				c.Start(t.Context())
				// Half a core for 2 seconds, shorter than one interval
				time.Sleep(2 * time.Second)
				writeFiles(t, dir, map[string]string{"cpu.stat": "usage_usec 2000000\n"})
				err := c.Stop()
				assert.NilError(t, err)

				assert.Assert(t, cmp.Len(reports, 1))
				assert.Check(t, cmp.DeepEqual(reports[0].CPU, []float64{0.5}))
				assert.Check(t, cmp.DeepEqual(reports[0].MemoryBytes, []uint64{tt.wantMemory}))
			})
		})
	}
}

func TestCollector_samples(t *testing.T) {
	var reports []Usage
	c := NewCollector(10*time.Millisecond, func(_ context.Context, u Usage) error {
		reports = append(reports, u)
		return nil
	}, WithHost(), WithCgroup(t.TempDir()))

	c.Start(t.Context())
	// Keep a core busy for a few intervals. This uses the real clock, as the samples
	// are of the host's real CPU use.
	busy(100 * time.Millisecond)
	err := c.Stop()
	assert.NilError(t, err)

	assert.Assert(t, cmp.Len(reports, 1))
	u := reports[0]
	assert.Check(t, len(u.CPU) > 1, "a sample every interval")
	assert.Check(t, cmp.Len(u.MemoryBytes, len(u.CPU)))
	var cores float64
	for _, c := range u.CPU {
		cores += c
	}
	assert.Check(t, cores > 0)
	for _, m := range u.MemoryBytes {
		assert.Check(t, m > 0)
	}
}

func TestCollector_reportEverySample(t *testing.T) {
	var reports []Usage
	c := NewCollector(10*time.Millisecond, func(_ context.Context, u Usage) error {
		reports = append(reports, u)
		return nil
	}, WithHost(), WithCgroup(t.TempDir()), WithReportEverySample())

	c.Start(t.Context())
	busy(100 * time.Millisecond)
	err := c.Stop()
	assert.NilError(t, err)

	assert.Assert(t, len(reports) > 2, "a report once the limits are read, after every sample, and at Stop")
	assert.Check(t, cmp.Len(reports[0].CPU, 0))
	for i := 1; i < len(reports); i++ {
		assert.Check(t, len(reports[i].CPU) >= len(reports[i-1].CPU))
	}
	assert.Check(t, len(reports[len(reports)-1].CPU) > 0)
}

func TestCollector_earlyReport(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a Windows container's use comes from its job object")
	}
	cgroupFiles := map[string]string{
		"cpu.max":        "max 100000",
		"memory.max":     "1000000000",
		"cpu.stat":       "usage_usec 1000000\n",
		"memory.current": "300000000\n",
		"memory.stat":    "inactive_file 0\n",
	}

	tests := []struct {
		name   string
		files  map[string]string
		runFor time.Duration
		hangs  bool

		wantEarly int
	}{
		{
			name:      "near the memory limit",
			files:     map[string]string{"memory.current": "950000000\n"},
			runFor:    time.Minute,
			wantEarly: 1,
		},
		{
			name:      "near the memory limit past the cooldown",
			files:     map[string]string{"memory.current": "950000000\n"},
			runFor:    6 * time.Minute,
			wantEarly: 2,
		},
		{
			name:      "near the memory limit, with an early report that hangs",
			files:     map[string]string{"memory.current": "950000000\n"},
			runFor:    3 * time.Minute,
			hangs:     true,
			wantEarly: 1,
		},
		{
			name: "stalled waiting for memory",
			files: map[string]string{
				"memory.pressure": "some avg10=25.00 avg60=5.00 avg300=1.00 total=4000000\n" +
					"full avg10=2.00 avg60=0.50 avg300=0.10 total=400000\n",
			},
			runFor:    time.Minute,
			wantEarly: 1,
		},
		{
			name: "neither",
			files: map[string]string{
				"memory.pressure": "some avg10=5.00 avg60=1.00 avg300=0.20 total=900000\n" +
					"full avg10=0.50 avg60=0.10 avg300=0.00 total=90000\n",
			},
			runFor: time.Minute,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				writeFiles(t, dir, cgroupFiles)
				writeFiles(t, dir, tt.files)
				var reports, early []Usage
				c := NewCollector(DefaultInterval, func(_ context.Context, u Usage) error {
					reports = append(reports, u)
					return nil
				}, WithCgroup(dir), WithEarlyReport(func(ctx context.Context, u Usage) error {
					early = append(early, u)
					if tt.hangs {
						<-ctx.Done()
						return ctx.Err()
					}
					return nil
				}))

				c.Start(t.Context())
				// Past the last sample, so it's taken before Stop
				time.Sleep(tt.runFor + time.Second)
				err := c.Stop()
				assert.NilError(t, err)

				assert.Assert(t, cmp.Len(early, tt.wantEarly))
				if tt.wantEarly > 0 {
					assert.Check(t, cmp.Len(early[0].MemoryBytes, 1), "an early report from the first sample")
				}
				assert.Assert(t, cmp.Len(reports, 1))
				assert.Check(t, cmp.Len(reports[0].MemoryBytes, int(tt.runFor/DefaultInterval)))
			})
		})
	}
}

func busy(d time.Duration) {
	for deadline := time.Now().Add(d); time.Now().Before(deadline); {
		runtime.Gosched()
	}
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600)
		assert.NilError(t, err)
	}
}
