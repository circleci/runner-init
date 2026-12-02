package cgroup

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

func TestLimits(t *testing.T) {
	const cpus, memory = 4.0, uint64(8589934592)

	tests := []struct {
		name      string
		cpuMax    string
		memoryMax string

		wantCPUs   float64
		wantMemory uint64
	}{
		{
			name:       "the cgroup's limits",
			cpuMax:     "50000 100000",
			memoryMax:  "1073741824",
			wantCPUs:   0.5,
			wantMemory: 1073741824,
		},
		{
			name:       "max is the capacity",
			cpuMax:     "max 100000",
			memoryMax:  "max",
			wantCPUs:   cpus,
			wantMemory: memory,
		},
		{
			name:       "above the capacity is the capacity",
			cpuMax:     "500000 100000",
			memoryMax:  "17179869184",
			wantCPUs:   cpus,
			wantMemory: memory,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFiles(t, dir, map[string]string{
				"cpu.max":    tt.cpuMax,
				"memory.max": tt.memoryMax,
			})

			gotCPUs, gotMemory, err := Limits(dir, cpus, memory)
			assert.NilError(t, err)
			assert.Check(t, cmp.Equal(gotCPUs, tt.wantCPUs))
			assert.Check(t, cmp.Equal(gotMemory, tt.wantMemory))
		})
	}

	t.Run("no cpu.max", func(t *testing.T) {
		_, _, err := Limits(t.TempDir(), cpus, memory)
		assert.Check(t, cmp.ErrorIs(err, fs.ErrNotExist))
	})
}

func TestSampler(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{
			"cpu.stat":       "usage_usec 1000000\nuser_usec 800000\n",
			"memory.current": "300000000\n",
			"memory.stat":    "anon 150000000\ninactive_file 100000000\n",
		})
		sample, err := Sampler(dir)
		assert.NilError(t, err)

		// Half a core for 10 seconds
		time.Sleep(10 * time.Second)
		writeFiles(t, dir, map[string]string{"cpu.stat": "usage_usec 6000000\n"})

		cores, memory, err := sample(t.Context())
		assert.NilError(t, err)
		assert.Check(t, cmp.Equal(cores, 0.5))
		assert.Check(t, cmp.Equal(memory, uint64(200000000)), "memory in use less the inactive page cache")
	})
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600)
		assert.NilError(t, err)
	}
}
