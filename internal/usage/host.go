package usage

import (
	"context"
	"regexp"
	"strings"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/net"
)

// networkInterfaces matches the host's physical network interfaces, such as eth0,
// ens5, enp0s3 and wlan0 on Linux, en0 on macOS, and Ethernet 2 and Wi-Fi on
// Windows. Virtual ones, such as lo, docker0, br-, veth, utun and vEthernet, would
// count a container's traffic more than once.
var networkInterfaces = regexp.MustCompile(`^(en|eth|wl|Ethernet|Wi-Fi)`)

// hostCapacity returns the host's logical CPUs and total memory
func hostCapacity(ctx context.Context) (cpus float64, memory uint64, err error) {
	n, err := cpu.CountsWithContext(ctx, true)
	if err != nil {
		return 0, 0, err
	}
	vm, err := mem.VirtualMemoryWithContext(ctx)
	if err != nil {
		return 0, 0, err
	}
	return float64(n), vm.Total, nil
}

// hostSampler samples the host's cores in use since the last sample, and its memory in use
func hostSampler(ctx context.Context) (sampler, error) {
	// With no interval, each call returns the CPU use since the last one
	if _, err := cpu.PercentWithContext(ctx, 0, true); err != nil {
		return nil, err
	}
	return func(ctx context.Context) (float64, uint64, error) {
		percents, err := cpu.PercentWithContext(ctx, 0, true)
		if err != nil {
			return 0, 0, err
		}
		var cores float64
		for _, p := range percents {
			cores += p / 100
		}
		memory, err := hostMemory(ctx)
		if err != nil {
			return 0, 0, err
		}
		return cores, memory, nil
	}, nil
}

// hostMemory returns the host's memory in use
func hostMemory(ctx context.Context) (uint64, error) {
	vm, err := mem.VirtualMemoryWithContext(ctx)
	if err != nil {
		return 0, err
	}
	return vm.Used, nil
}

// networkBytes adds up the bytes received and sent on the network interfaces that count
func networkBytes(ctx context.Context, onHost bool) (rx, tx uint64, err error) {
	nics, err := net.IOCountersWithContext(ctx, true)
	if err != nil {
		return 0, 0, err
	}
	for _, nic := range nics {
		if countedInterface(nic.Name, onHost) {
			rx += nic.BytesRecv
			tx += nic.BytesSent
		}
	}
	return rx, tx, nil
}

// countedInterface reports whether an interface's bytes count. They're the physical
// interfaces, and in a container also vEthernet, a Windows container's own adapter.
func countedInterface(name string, onHost bool) bool {
	return networkInterfaces.MatchString(name) || !onHost && strings.HasPrefix(name, "vEthernet")
}
