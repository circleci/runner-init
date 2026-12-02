package usage

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/circleci/ex/testing/testcontext"
	"golang.org/x/sys/unix"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

func TestCollect(t *testing.T) {
	var info unix.Sysinfo_t
	assert.NilError(t, unix.Sysinfo(&info))
	nodeCPUs, nodeMemory := runtime.NumCPU(), info.Totalram*uint64(info.Unit)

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
			name:       "max is the node's",
			cpuMax:     "max 100000",
			memoryMax:  "max",
			wantCPUs:   float64(nodeCPUs),
			wantMemory: nodeMemory,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeCgroupFiles(t, dir, map[string]string{
				"cpu.max":        tt.cpuMax,
				"memory.max":     tt.memoryMax,
				"cpu.stat":       "usage_usec 1000000\n",
				"memory.current": "300000000\n",
				"memory.stat":    "inactive_file 100000000\n",
			})
			ctx, cancel := context.WithCancel(testcontext.Background())
			cancel()

			u, err := Collect(ctx, dir, time.Hour)
			assert.NilError(t, err)
			assert.Check(t, cmp.Equal(u.CPUCount, tt.wantCPUs))
			assert.Check(t, cmp.Equal(u.MemoryLimitBytes, tt.wantMemory))
			assert.Check(t, cmp.Equal(u.Scope, ScopePrimary))
		})
	}

	t.Run("no cgroup v2 is the node's", func(t *testing.T) {
		ctx, cancel := context.WithCancel(testcontext.Background())
		cancel()

		u, err := Collect(ctx, t.TempDir(), time.Hour)
		assert.NilError(t, err)
		assert.Check(t, cmp.Equal(u.CPUCount, float64(nodeCPUs)))
		assert.Check(t, cmp.Equal(u.MemoryLimitBytes, nodeMemory))
		assert.Check(t, cmp.Len(u.CPU, 0))
	})
}

func TestNetDevBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dev")
	err := os.WriteFile(path, []byte(`Inter-|   Receive                            |  Transmit
 face |bytes packets errs drop fifo frame compressed multicast|bytes packets errs drop fifo colls carrier compressed
    lo: 1000 10 0 0 0 0 0 0 1000 10 0 0 0 0 0 0
  eth0: 2000 20 0 0 0 0 0 0 3000 30 0 0 0 0 0 0
  eth1:  500  5 0 0 0 0 0 0  700  7 0 0 0 0 0 0
`), 0o600)
	assert.NilError(t, err)

	rx, tx, err := netDevBytes(path)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(rx, uint64(2500)), "every interface but loopback")
	assert.Check(t, cmp.Equal(tx, uint64(3700)))
}

func writeCgroupFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600)
		assert.NilError(t, err)
	}
}
