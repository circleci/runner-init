package usage

import (
	"fmt"
	"testing"
	"time"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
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
	_, _, err := networkBytes(t.Context(), true)
	assert.NilError(t, err)
	_, _, err = networkBytes(t.Context(), false)
	assert.NilError(t, err)
}

func TestCountedInterface(t *testing.T) {
	tests := []struct {
		name   string
		onHost bool

		want bool
	}{
		{
			name:   "eth0",
			onHost: true,
			want:   true,
		},
		{
			name:   "vEthernet (nat)",
			onHost: true,
			want:   false,
		},
		{
			name: "vEthernet (Ethernet)",
			want: true,
		},
		{
			name: "docker0",
			want: false,
		},
		{
			name: "lo",
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s on the host %t", tt.name, tt.onHost), func(t *testing.T) {
			assert.Check(t, cmp.Equal(countedInterface(tt.name, tt.onHost), tt.want))
		})
	}
}
