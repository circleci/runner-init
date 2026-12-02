package usage

import (
	"context"
	"fmt"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A Windows container's processes share one job object, which enforces its limits and
// accounts its use. The process's own job is queried with a nil handle.
const (
	jobObjectMemoryUsageInformation = 28
	cpuRateControlEnable            = 0x1
	cpuRateControlHardCap           = 0x4
)

var procGlobalMemoryStatusEx = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")

func nodeCapacity() (float64, uint64, error) {
	var m struct {
		Length               uint32
		MemoryLoad           uint32
		TotalPhys            uint64
		AvailPhys            uint64
		TotalPageFile        uint64
		AvailPageFile        uint64
		TotalVirtual         uint64
		AvailVirtual         uint64
		AvailExtendedVirtual uint64
	}
	m.Length = uint32(unsafe.Sizeof(m))
	//#nosec:G103 // the Windows API takes a pointer
	if r, _, err := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m))); r == 0 {
		return 0, 0, err
	}
	return float64(runtime.NumCPU()), m.TotalPhys, nil
}

// containerLimits returns the job's CPU and memory limits. A limit above cpus or memory
// is cpus or memory.
func containerLimits(_ string, cpus float64, memory uint64) (float64, uint64, error) {
	var rate struct {
		ControlFlags uint32
		CPURate      uint32
	}
	if err := queryJob(windows.JobObjectCpuRateControlInformation, &rate); err != nil {
		return 0, 0, err
	}
	// The rate is the share of all CPUs' cycles, out of 10,000
	if rate.ControlFlags&cpuRateControlEnable != 0 && rate.ControlFlags&cpuRateControlHardCap != 0 {
		cpus = min(cpus, cpus*float64(rate.CPURate)/10000)
	}

	var limit windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if err := queryJob(windows.JobObjectExtendedLimitInformation, &limit); err != nil {
		return 0, 0, err
	}
	if limit.BasicLimitInformation.LimitFlags&windows.JOB_OBJECT_LIMIT_JOB_MEMORY != 0 {
		memory = min(memory, uint64(limit.JobMemoryLimit))
	}
	return cpus, memory, nil
}

// containerSampler returns the cores in use since its last call, as the job's CPU time
// over wall-clock time, and the job's committed memory, which its limit applies to
func containerSampler(string) (func(context.Context) (float64, uint64, error), error) {
	lastUsage, err := jobCPUTime()
	if err != nil {
		return nil, err
	}
	lastAt := time.Now()
	return func(context.Context) (float64, uint64, error) {
		usage, err := jobCPUTime()
		if err != nil {
			return 0, 0, err
		}
		now := time.Now()
		cores := float64(usage-lastUsage) / float64(now.Sub(lastAt))
		lastUsage, lastAt = usage, now

		var memory struct {
			JobMemory         uint64
			PeakJobMemoryUsed uint64
		}
		if err := queryJob(jobObjectMemoryUsageInformation, &memory); err != nil {
			return 0, 0, err
		}
		return cores, memory.JobMemory, nil
	}, nil
}

func jobCPUTime() (time.Duration, error) {
	var accounting struct {
		TotalUserTime             int64
		TotalKernelTime           int64
		ThisPeriodTotalUserTime   int64
		ThisPeriodTotalKernelTime int64
		TotalPageFaultCount       uint32
		TotalProcesses            uint32
		ActiveProcesses           uint32
		TotalTerminatedProcesses  uint32
	}
	if err := queryJob(windows.JobObjectBasicAccountingInformation, &accounting); err != nil {
		return 0, err
	}
	// The times are in 100ns units
	return time.Duration(accounting.TotalUserTime+accounting.TotalKernelTime) * 100, nil
}

func queryJob[T any](class int32, info *T) error {
	//#nosec:G103 // the Windows API takes a pointer
	err := windows.QueryInformationJobObject(0, class, uintptr(unsafe.Pointer(info)), uint32(unsafe.Sizeof(*info)), nil)
	if err != nil {
		// Such as when the process isn't in a job, outside a container
		return fmt.Errorf("%w: %w", errNoSource, err)
	}
	return nil
}

// networkBytes adds up the bytes received and sent on every interface but loopback, in
// the container's network compartment, which every container in a pod shares
func networkBytes() (rx, tx uint64, err error) {
	var table *windows.MibIfTable2
	if err := windows.GetIfTable2Ex(windows.MibIfTableNormal, &table); err != nil {
		return 0, 0, err
	}
	//#nosec:G103 // the Windows API returns a pointer
	defer windows.FreeMibTable(unsafe.Pointer(table))

	//#nosec:G103 // the Windows API returns a pointer
	for _, row := range unsafe.Slice(&table.Table[0], table.NumEntries) {
		if row.Type != windows.IF_TYPE_SOFTWARE_LOOPBACK {
			rx, tx = rx+row.InOctets, tx+row.OutOctets
		}
	}
	return rx, tx, nil
}
