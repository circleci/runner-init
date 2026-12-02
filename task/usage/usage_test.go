package usage

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/circleci/runner-init/clients/runner"
)

func TestReadPod(t *testing.T) {
	updatedAt := time.Date(2026, time.December, 2, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name    string
		content string

		wantUsage     runner.Usage
		wantUpdatedAt time.Time
		wantErr       string
	}{
		{
			name: "the pod's use and limits",
			content: `{"cpu": [0.5, 1.5], "memory_bytes": [100, 200], "cpu_count": 2.5,
				"memory_limit_bytes": 1024, "updated_at": "2026-12-02T12:00:00Z"}`,
			wantUsage: runner.Usage{
				CPU:              []float64{0.5, 1.5},
				MemoryBytes:      []uint64{100, 200},
				CPUCount:         2.5,
				MemoryLimitBytes: 1024,
				Scope:            ScopePod,
			},
			wantUpdatedAt: updatedAt,
		},
		{
			name:    "malformed",
			content: `{"cpu": [`,
			wantErr: "unexpected end of JSON input",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			err := os.WriteFile(filepath.Join(dir, PodFile), []byte(tt.content), 0o600)
			assert.NilError(t, err)

			u, updatedAt, err := ReadPod(dir)
			if tt.wantErr != "" {
				assert.Check(t, cmp.ErrorContains(err, tt.wantErr))
				return
			}
			assert.NilError(t, err)
			assert.Check(t, cmp.DeepEqual(u, tt.wantUsage))
			assert.Check(t, updatedAt.Equal(tt.wantUpdatedAt))
		})
	}

	t.Run("missing", func(t *testing.T) {
		_, _, err := ReadPod(t.TempDir())
		assert.Check(t, cmp.ErrorIs(err, fs.ErrNotExist))
	})
}
