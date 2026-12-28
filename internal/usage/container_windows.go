package usage

import (
	"context"
	"fmt"
	"io/fs"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A Windows container runs in a server silo, a job object that enforces its limits and
// accounts its use
const (
	jobObjectMemoryUsageInformation = 28
	jobObjectSiloBasicInformation   = 36
	cpuRateControlEnable            = 0x1
	cpuRateControlHardCap           = 0x4
)

// containerLimits returns the CPU and memory limits of the Windows container the process
// runs in, and dir is unused. A limit above cpus or memory is cpus or memory. Outside a
// container, it returns fs.ErrNotExist.
func containerLimits(_ string, cpus float64, memory uint64) (float64, uint64, error) {
	if err := inContainer(); err != nil {
		return 0, 0, err
	}
	return jobLimits(0, cpus, memory)
}

// containerSampler samples the Windows container the process runs in, and dir is unused.
// Its cores in use are its CPU time over the time since the last sample, and its memory
// is its committed memory, which its limit applies to. Outside a container, it returns
// fs.ErrNotExist.
func containerSampler(string) (sampler, error) {
	if err := inContainer(); err != nil {
		return nil, err
	}
	return jobSampler(0)
}

// inContainer checks that the process's own job object is a server silo. A process
// outside a job, or in another job, isn't in a container.
func inContainer() error {
	var silo struct {
		SiloID            uint32
		SiloParentID      uint32
		NumberOfProcesses uint32
		IsInServerSilo    bool
		Reserved          [3]byte
	}
	if err := queryJob(0, jobObjectSiloBasicInformation, &silo); err != nil || !silo.IsInServerSilo {
		return fmt.Errorf("not in a Windows container: %w", fs.ErrNotExist)
	}
	return nil
}

func jobLimits(job windows.Handle, cpus float64, memory uint64) (float64, uint64, error) {
	var rate struct {
		ControlFlags uint32
		CPURate      uint32
	}
	if err := queryJob(job, windows.JobObjectCpuRateControlInformation, &rate); err != nil {
		return 0, 0, err
	}
	// The rate is the share of all CPUs' cycles, out of 10,000
	if rate.ControlFlags&cpuRateControlEnable != 0 && rate.ControlFlags&cpuRateControlHardCap != 0 {
		cpus = min(cpus, cpus*float64(rate.CPURate)/10000)
	}

	var limit windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if err := queryJob(job, windows.JobObjectExtendedLimitInformation, &limit); err != nil {
		return 0, 0, err
	}
	if limit.BasicLimitInformation.LimitFlags&windows.JOB_OBJECT_LIMIT_JOB_MEMORY != 0 {
		memory = min(memory, uint64(limit.JobMemoryLimit))
	}
	return cpus, memory, nil
}

func jobSampler(job windows.Handle) (sampler, error) {
	lastUsage, err := jobCPUTime(job)
	if err != nil {
		return nil, err
	}
	lastAt := time.Now()
	return func(context.Context) (float64, uint64, error) {
		usage, err := jobCPUTime(job)
		if err != nil {
			return 0, 0, err
		}
		now := time.Now()
		cores := float64(usage-lastUsage) / float64(now.Sub(lastAt))
		lastUsage, lastAt = usage, now

		memory, err := jobMemory(job)
		if err != nil {
			return 0, 0, err
		}
		return cores, memory, nil
	}, nil
}

// containerMemory returns the Windows container's committed memory, and dir is unused
func containerMemory(string) (uint64, error) {
	return jobMemory(0)
}

func jobMemory(job windows.Handle) (uint64, error) {
	var memory jobMemoryUsage
	if err := queryJob(job, jobObjectMemoryUsageInformation, &memory); err != nil {
		return 0, err
	}
	return memory.JobMemory, nil
}

// containerPeakMemory returns the Windows container's peak committed memory
func containerPeakMemory(string) (uint64, error) {
	return jobPeakMemory(0)
}

func jobPeakMemory(job windows.Handle) (uint64, error) {
	var memory jobMemoryUsage
	if err := queryJob(job, jobObjectMemoryUsageInformation, &memory); err != nil {
		return 0, err
	}
	return memory.PeakJobMemoryUsed, nil
}

type jobMemoryUsage struct {
	JobMemory         uint64
	PeakJobMemoryUsed uint64
}

func jobCPUTime(job windows.Handle) (time.Duration, error) {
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
	if err := queryJob(job, windows.JobObjectBasicAccountingInformation, &accounting); err != nil {
		return 0, err
	}
	// The times are in 100ns units
	return time.Duration(accounting.TotalUserTime+accounting.TotalKernelTime) * 100, nil
}

// queryJob queries a job object, where a nil handle is the process's own job
func queryJob[T any](job windows.Handle, class int32, info *T) error {
	//#nosec:G103 // the Windows API takes a pointer
	return windows.QueryInformationJobObject(job, class, uintptr(unsafe.Pointer(info)), uint32(unsafe.Sizeof(*info)), nil)
}
