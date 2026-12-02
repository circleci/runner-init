package usage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/circleci/runner-init/clients/runner"
)

const (
	ScopePod     = "pod"
	ScopePrimary = "primary"
)

// PodFile is where the logging sidecar writes the whole pod's use and limits
const PodFile = "usage.json"

var errNoSource = errors.New("no source of the container's own use")

// Collect samples the primary container's CPU and memory every interval until ctx is
// done, and counts the pod's network bytes over that time. Its limits are the
// container's, or the node's when the container has none to read.
func Collect(ctx context.Context, cgroupDir string, interval time.Duration) (runner.Usage, error) {
	u := runner.Usage{CPU: []float64{}, MemoryBytes: []uint64{}, Scope: ScopePrimary}

	cpus, memory, err := nodeCapacity()
	if err != nil {
		return u, err
	}
	u.CPUCount, u.MemoryLimitBytes = cpus, memory

	cpus, memory, err = containerLimits(cgroupDir, cpus, memory)
	if errors.Is(err, errNoSource) {
		return u, nil
	}
	if err != nil {
		return u, err
	}
	u.CPUCount, u.MemoryLimitBytes = cpus, memory

	sample, err := containerSampler(cgroupDir)
	if err != nil {
		return u, err
	}
	startRx, startTx, err := networkBytes()
	if err != nil {
		return u, err
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			cores, memory, err := sample(ctx)
			if err != nil {
				return u, err
			}
			u.CPU = append(u.CPU, cores)
			u.MemoryBytes = append(u.MemoryBytes, memory)

		case <-ctx.Done():
			rx, tx, err := networkBytes()
			if err != nil {
				return u, err
			}
			// A counter goes backwards when an interface resets
			if rx > startRx {
				u.NetworkBytesRx = rx - startRx
			}
			if tx > startTx {
				u.NetworkBytesTx = tx - startTx
			}
			return u, nil
		}
	}
}

func ReadPod(dir string) (runner.Usage, time.Time, error) {
	content, err := os.ReadFile(filepath.Join(dir, PodFile)) //nolint:gosec // G304: the shared readiness directory
	if err != nil {
		return runner.Usage{}, time.Time{}, err
	}

	var pod struct {
		CPU              []float64 `json:"cpu"`
		MemoryBytes      []uint64  `json:"memory_bytes"`
		CPUCount         float64   `json:"cpu_count"`
		MemoryLimitBytes uint64    `json:"memory_limit_bytes"`
		UpdatedAt        time.Time `json:"updated_at"`
	}
	if err := json.Unmarshal(content, &pod); err != nil {
		return runner.Usage{}, time.Time{}, err
	}
	return runner.Usage{
		CPU:              pod.CPU,
		MemoryBytes:      pod.MemoryBytes,
		CPUCount:         pod.CPUCount,
		MemoryLimitBytes: pod.MemoryLimitBytes,
		Scope:            ScopePod,
	}, pod.UpdatedAt, nil
}
