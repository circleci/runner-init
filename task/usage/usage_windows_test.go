package usage

import (
	"context"
	"testing"
	"time"

	"github.com/circleci/ex/testing/testcontext"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

func TestCollect(t *testing.T) {
	ctx, cancel := context.WithCancel(testcontext.Background())
	cancel()

	u, err := Collect(ctx, "", time.Hour)
	assert.NilError(t, err)
	assert.Check(t, u.CPUCount > 0)
	assert.Check(t, u.MemoryLimitBytes > 0)
	assert.Check(t, cmp.Equal(u.Scope, ScopePrimary))
}

func TestNetworkBytes(t *testing.T) {
	_, _, err := networkBytes()
	assert.NilError(t, err)
}
