package usage

import (
	"testing"
	"time"

	"gotest.tools/v3/assert"
)

func TestHostCapacity(t *testing.T) {
	cpus, memory, err := hostCapacity(t.Context())
	assert.NilError(t, err)
	assert.Check(t, cpus > 0)
	assert.Check(t, memory > 0)
}

func TestHostSampler(t *testing.T) {
	sample, err := hostSampler(t.Context())
	assert.NilError(t, err)

	time.Sleep(100 * time.Millisecond)
	cores, memory, err := sample(t.Context())
	assert.NilError(t, err)
	assert.Check(t, cores >= 0)
	assert.Check(t, memory > 0)
}

func TestNetworkBytes(t *testing.T) {
	_, _, err := networkBytes(t.Context())
	assert.NilError(t, err)
}
