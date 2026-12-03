package usage

import (
	"io/fs"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

func TestContainerLimits_outsideAContainer(t *testing.T) {
	_, _, err := containerLimits("", 4, 8589934592)
	assert.Check(t, cmp.ErrorIs(err, fs.ErrNotExist))

	_, err = containerSampler("")
	assert.Check(t, cmp.ErrorIs(err, fs.ErrNotExist))
}

// The job tests use job objects that aren't server silos, as a test can't create one

func TestJobLimits(t *testing.T) {
	const cpus, memory = 4.0, uint64(8589934592)

	tests := []struct {
		name        string
		rateFlags   uint32
		rate        uint32
		memoryLimit uint64

		wantCPUs   float64
		wantMemory uint64
	}{
		{
			name:        "the job's limits",
			rateFlags:   cpuRateControlEnable | cpuRateControlHardCap,
			rate:        5000,
			memoryLimit: 4294967296,
			wantCPUs:    2,
			wantMemory:  4294967296,
		},
		{
			name:       "no limits are the capacity",
			wantCPUs:   cpus,
			wantMemory: memory,
		},
		{
			name:       "a rate without a hard cap is the capacity",
			rateFlags:  cpuRateControlEnable,
			rate:       5000,
			wantCPUs:   cpus,
			wantMemory: memory,
		},
		{
			name:        "above the capacity is the capacity",
			memoryLimit: 17179869184,
			wantCPUs:    cpus,
			wantMemory:  memory,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			job := newJob(t)
			if tt.rateFlags != 0 {
				rate := struct {
					ControlFlags uint32
					CPURate      uint32
				}{ControlFlags: tt.rateFlags, CPURate: tt.rate}
				setJob(t, job, windows.JobObjectCpuRateControlInformation, &rate)
			}
			if tt.memoryLimit != 0 {
				limit := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
					BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
						LimitFlags: windows.JOB_OBJECT_LIMIT_JOB_MEMORY,
					},
					JobMemoryLimit: uintptr(tt.memoryLimit),
				}
				setJob(t, job, windows.JobObjectExtendedLimitInformation, &limit)
			}

			gotCPUs, gotMemory, err := jobLimits(job, cpus, memory)
			assert.NilError(t, err)
			assert.Check(t, cmp.Equal(gotCPUs, tt.wantCPUs))
			assert.Check(t, cmp.Equal(gotMemory, tt.wantMemory))
		})
	}
}

func TestJobSampler(t *testing.T) {
	job := newJob(t)
	// The test process stays in the job until it exits
	err := windows.AssignProcessToJobObject(job, windows.CurrentProcess())
	assert.NilError(t, err)

	sample, err := jobSampler(job)
	assert.NilError(t, err)

	time.Sleep(100 * time.Millisecond)
	cores, memory, err := sample(t.Context())
	assert.NilError(t, err)
	assert.Check(t, cores >= 0)
	assert.Check(t, memory > 0)

	peak, err := jobPeakMemory(job)
	assert.NilError(t, err)
	assert.Check(t, peak >= memory)
}

func newJob(t *testing.T) windows.Handle {
	t.Helper()
	job, err := windows.CreateJobObject(nil, nil)
	assert.NilError(t, err)
	t.Cleanup(func() { _ = windows.CloseHandle(job) })
	return job
}

func setJob[T any](t *testing.T, job windows.Handle, class uint32, info *T) {
	t.Helper()
	//#nosec:G103 // the Windows API takes a pointer
	_, err := windows.SetInformationJobObject(job, class, uintptr(unsafe.Pointer(info)), uint32(unsafe.Sizeof(*info)))
	assert.NilError(t, err)
}
