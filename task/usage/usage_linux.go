package usage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/circleci/runner-init/internal/cgroup"
)

const procNetDev = "/proc/net/dev"

func nodeCapacity() (float64, uint64, error) {
	var info unix.Sysinfo_t
	if err := unix.Sysinfo(&info); err != nil {
		return 0, 0, err
	}
	return float64(runtime.NumCPU()), info.Totalram * uint64(info.Unit), nil
}

func containerLimits(cgroupDir string, cpus float64, memory uint64) (float64, uint64, error) {
	cpus, memory, err := cgroup.Limits(cgroupDir, cpus, memory)
	if errors.Is(err, fs.ErrNotExist) {
		// There's no cgroup v2, such as on a cgroup v1 node
		return 0, 0, fmt.Errorf("%w: %w", errNoSource, err)
	}
	return cpus, memory, err
}

func containerSampler(cgroupDir string) (func(context.Context) (float64, uint64, error), error) {
	return cgroup.Sampler(cgroupDir)
}

func networkBytes() (rx, tx uint64, err error) {
	return netDevBytes(procNetDev)
}

// netDevBytes adds up the bytes received and sent on every interface but loopback.
// Every container in a pod shares its network namespace.
func netDevBytes(path string) (rx, tx uint64, err error) {
	content, err := os.ReadFile(path) //nolint:gosec // G304: procNetDev, or a test file
	if err != nil {
		return 0, 0, err
	}
	for line := range strings.Lines(string(content)) {
		name, counters, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(name) == "lo" {
			continue
		}
		fields := strings.Fields(counters)
		if len(fields) < 9 {
			return 0, 0, fmt.Errorf("%s has too few counters for %s", path, strings.TrimSpace(name))
		}
		r, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			return 0, 0, err
		}
		t, err := strconv.ParseUint(fields[8], 10, 64)
		if err != nil {
			return 0, 0, err
		}
		rx, tx = rx+r, tx+t
	}
	return rx, tx, nil
}
