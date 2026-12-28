//go:build !windows

package usage

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// containerLimits returns the cgroup v2 CPU and memory limits in dir. A limit of max, or
// one above cpus or memory, is cpus or memory. A cgroup without cpu.max, such as the
// root, returns fs.ErrNotExist.
func containerLimits(dir string, cpus float64, memory uint64) (float64, uint64, error) {
	cpuMax, err := os.ReadFile(filepath.Join(dir, "cpu.max")) //#nosec:G304 // a cgroup's own files
	if err != nil {
		return 0, 0, err
	}
	// A quota of max doesn't scan
	var quota, period float64
	if _, err := fmt.Sscan(string(cpuMax), &quota, &period); err == nil {
		cpus = min(cpus, quota/period)
	}
	memoryMax, err := cgroupValue(dir, "memory.max", "")
	if err != nil {
		return 0, 0, err
	}
	return cpus, min(memory, memoryMax), nil
}

// containerSampler samples the cgroup's use. Its cores in use are its CPU time over the
// time since the last sample, and its memory excludes the inactive page cache, which the
// kernel can reclaim.
func containerSampler(dir string) (sampler, error) {
	lastUsage, err := cgroupValue(dir, "cpu.stat", "usage_usec")
	if err != nil {
		return nil, err
	}
	lastAt := time.Now()
	return func(context.Context) (float64, uint64, error) {
		usage, err := cgroupValue(dir, "cpu.stat", "usage_usec")
		if err != nil {
			return 0, 0, err
		}
		now := time.Now()
		cores := float64(usage-lastUsage) / float64(now.Sub(lastAt).Microseconds())
		lastUsage, lastAt = usage, now

		memory, err := containerMemory(dir)
		if err != nil {
			return 0, 0, err
		}
		return cores, memory, nil
	}, nil
}

// containerMemory returns the cgroup's memory in use, excluding the inactive page cache
func containerMemory(dir string) (uint64, error) {
	memory, err := cgroupValue(dir, "memory.current", "")
	if err != nil {
		return 0, err
	}
	inactive, err := cgroupValue(dir, "memory.stat", "inactive_file")
	if err != nil {
		return 0, err
	}
	return memory - min(inactive, memory), nil
}

// containerPeakMemory returns the cgroup's peak memory, from Linux 5.19
func containerPeakMemory(dir string) (uint64, error) {
	return cgroupValue(dir, "memory.peak", "")
}

// cgroupValue returns the number in a cgroup file, or with a key, its number in a file
// of "key value" lines, such as cpu.stat. A value of max is the largest uint64.
func cgroupValue(dir, file, key string) (uint64, error) {
	content, err := os.ReadFile(filepath.Join(dir, file)) //#nosec:G304 // a cgroup's own files
	if err != nil {
		return 0, err
	}
	value := strings.TrimSpace(string(content))
	if key != "" {
		value = ""
		for line := range strings.Lines(string(content)) {
			if k, v, _ := strings.Cut(strings.TrimSpace(line), " "); k == key {
				value = v
			}
		}
		if value == "" {
			return 0, fmt.Errorf("%s has no %s", file, key)
		}
	}
	if value == "max" {
		return math.MaxUint64, nil
	}
	return strconv.ParseUint(value, 10, 64)
}
