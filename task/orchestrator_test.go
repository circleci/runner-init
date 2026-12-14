package task

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/circleci/ex/testing/testcontext"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
	"gotest.tools/v3/poll"

	"github.com/circleci/runner-init/clients/runner"
	"github.com/circleci/runner-init/internal/testing/fakerunnerapi"
	"github.com/circleci/runner-init/internal/usage"
	helpers "github.com/circleci/runner-init/task/internal/testing"
)

var testOnce sync.Once

func TestOrchestrator(t *testing.T) {
	if os.Getenv("BE_TASK_AGENT") == "true" {
		// If BE_TASK_AGENT is set, then this test will run itself as a fake task agent.
		// This provides a way to run checks against the task agent command.
		beFakeTaskAgent(t)
		return
	}

	testOnce.Do(func() {
		// Reduce the process reap timeout to speed up the tests
		reapTimeout = 500 * time.Millisecond
	})

	// Re-parent any child processes to us to simulate the orchestrator being init
	helpers.ReparentChildren(t)

	testPath := os.Args[0]
	scratchDir := t.TempDir()
	defaultConfig := Config{
		Token:         "testtoken",
		TaskAgentPath: testPath + " -test.run=TestOrchestrator",
		Allocation:    "testalloc",
		EnableUsage:   true,
	}
	tests := []struct {
		name string

		config          Config
		env             map[string]string
		gracePeriod     time.Duration
		timeout         time.Duration
		additionalTasks []fakerunnerapi.Task
		cleanup         func()

		wantError        string
		wantTimeout      bool
		wantTaskUnclaims []fakerunnerapi.TaskUnclaim
		wantTaskEvents   []fakerunnerapi.TaskEvent
		wantUsages       int
		extraChecks      []func(t *testing.T)
	}{
		{
			name:       "happy path",
			wantUsages: 1,
			env: map[string]string{
				"CIRCLECI_GOAT_CONFIG": "{}",
			},
			config: defaultConfig,
		},
		{
			name: "custom entrypoint",
			config: Config{
				Cmd: []string{
					shell(t), "-c", fmt.Sprintf("touch %s", filepath.ToSlash(filepath.Join(scratchDir, "testfile"))),
				},
				Token:         "testtoken",
				TaskAgentPath: testPath + " -test.run=TestOrchestrator",
			},
			extraChecks: []func(t *testing.T){
				func(t *testing.T) {
					_, err := os.Stat(filepath.Join(scratchDir, "/testfile"))
					assert.NilError(t, err, "expected custom entrypoint to create file")
				},
			},
		},
		{
			name:        "finish within grace period",
			config:      defaultConfig,
			timeout:     500 * time.Millisecond,
			gracePeriod: 2 * time.Second,
			wantError:   "",
		},
		{
			name:       "zombie processes are reaped",
			wantUsages: 1,
			config:     defaultConfig,
			env: map[string]string{
				"SIMULATE_A_ZOMBIE_PROCESS": filepath.ToSlash(filepath.Join(scratchDir, "task.pid")),
			},
			extraChecks: []func(t *testing.T){
				func(t *testing.T) {
					b, err := os.ReadFile(filepath.Join(scratchDir, "task.pid")) //nolint:gosec // this is a test
					assert.NilError(t, err)

					pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
					assert.NilError(t, err)

					time.Sleep(20 * time.Second)

					check := func(poll.LogT) poll.Result {
						t.Logf("Checking for PID: %d", pid)
						p, err := os.FindProcess(pid)
						if runtime.GOOS == "windows" {
							if err != nil {
								assert.Check(t, cmp.ErrorContains(err, "OpenProcess: The parameter is incorrect."),
									"an error implies the process is dead")
								return poll.Success()
							}
						} else if err == nil {
							err = p.Signal(syscall.Signal(0))
							if errors.Is(err, os.ErrProcessDone) {
								return poll.Success()
							}
						}
						return poll.Continue("process checks failed")
					}
					poll.WaitOn(t, check, poll.WithTimeout(2*time.Minute))
				},
			},
		},
		{
			name:       "wait for service containers",
			wantUsages: 1,
			config: func() Config {
				readinessFilePath := t.TempDir() + "/ready"
				go func() {
					_, _ = os.Create(readinessFilePath) //nolint:gosec
				}()

				c := defaultConfig
				c.ReadinessFilePath = readinessFilePath
				return c
			}(),
			wantError: "",
		},
		{
			name:   "error: interrupted task",
			config: defaultConfig,
			env: map[string]string{
				"SIMULATE_RUNNING_A_TASK": "true",
			},
			timeout: 500 * time.Millisecond,
			wantError: "error on shutdown: task agent process is still running, " +
				"which could interrupt the task. Possible reasons include the Pod being evicted or deleted",
			wantTaskEvents: []fakerunnerapi.TaskEvent{
				{
					Allocation:     defaultConfig.Allocation,
					TimestampMilli: time.Now().UnixMilli(),
					Message: []byte("error on shutdown: task agent process is still running, " +
						"which could interrupt the task. Possible reasons include the Pod being evicted or deleted: " +
						"Check container logs for more details"),
				},
			},
		},
		{
			name:       "error: task agent encountered fatal error",
			wantUsages: 1,
			config:     defaultConfig,
			env: map[string]string{
				"SIMULATE_FATAL_ERROR": "true",
			},
			wantError: "error while executing task agent: " +
				"task agent command exited with an unexpected error: exit status 1",
			wantTaskEvents: []fakerunnerapi.TaskEvent{
				{
					Allocation:     defaultConfig.Allocation,
					TimestampMilli: time.Now().UnixMilli(),
					Message: []byte("error while executing task agent: " +
						"task agent command exited with an unexpected error: exit status 1: fatal!!!: " +
						"Check container logs for more details"),
				},
			},
		},
		{
			name: "retryable error: task agent failed to start",
			config: Config{
				TaskID:        "retry",
				Token:         "retry-token",
				TaskAgentPath: "thiswontstart",
			},
			wantError: "",
			wantTaskUnclaims: []fakerunnerapi.TaskUnclaim{
				{
					ID:    "retry",
					Token: "retry-token",
				},
			},
		},
		{
			name: "retryable error: service containers didn't become ready in time",
			config: func() Config {
				waitForReadinessTimeout = 1 * time.Millisecond
				c := defaultConfig
				c.ReadinessFilePath = "does-not-exist"
				return c
			}(),
			cleanup: func() {
				waitForReadinessTimeout = 10 * time.Minute
			},
			wantError: "error waiting for service containers to become ready: context deadline exceeded",
			wantTaskUnclaims: []fakerunnerapi.TaskUnclaim{
				{
					Token: "testtoken",
				},
			},
			wantTaskEvents: []fakerunnerapi.TaskEvent{
				{
					Allocation:     defaultConfig.Allocation,
					TimestampMilli: time.Now().UnixMilli(),
					Message: []byte("error waiting for service containers to become ready: context deadline exceeded: " +
						"Check container logs for more details"),
				},
			},
		},
		{
			name: "retryable error: an unsafe retry",
			config: Config{
				TaskID:              "retry",
				EnableUnsafeRetries: true,
				Token:               "retry-token",
				TaskAgentPath:       defaultConfig.TaskAgentPath,
			},
			env: map[string]string{
				"SIMULATE_FATAL_ERROR": "true",
			},
			wantError: "",
			wantTaskUnclaims: []fakerunnerapi.TaskUnclaim{
				{
					ID:    "retry",
					Token: "retry-token",
				},
			},
		},
		{
			name: "error: retryable, but exhausted all retries",
			config: Config{
				TaskID:        "no-retry",
				Token:         "no-retry-token",
				TaskAgentPath: "thiswontstart",
			},
			additionalTasks: []fakerunnerapi.Task{
				{
					ID:           "no-retry",
					Token:        "no-retry-token",
					UnclaimCount: 3,
				},
			},
			wantError: "failed to retry task: exhausted all task retries",
			wantTaskUnclaims: []fakerunnerapi.TaskUnclaim{
				{
					ID:    "no-retry",
					Token: "no-retry-token",
				},
			},
			wantTaskEvents: []fakerunnerapi.TaskEvent{
				{
					TimestampMilli: time.Now().UnixMilli(),
					Message: []byte("error while executing task agent: " +
						"failed to start task agent command: " +
						"exec: thiswontstart: executable file not found in " + pathEnv(t) +
						": Check container logs for more details"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("BE_TASK_AGENT", "true")

			if tt.cleanup != nil {
				t.Cleanup(tt.cleanup)
			}

			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			ctx := testcontext.Background()
			if tt.timeout == 0 {
				tt.timeout = 20 * time.Second
			}
			ctx, cancel := context.WithTimeout(ctx, tt.timeout)
			defer cancel()

			c := tt.config

			defaultTask := fakerunnerapi.Task{
				ID:         c.TaskID,
				Token:      c.Token,
				Allocation: c.Allocation,
			}
			runnerAPI := fakerunnerapi.New(ctx, append(tt.additionalTasks, defaultTask))
			server := httptest.NewServer(runnerAPI)
			defer server.Close()

			r := runner.NewClient(runner.ClientConfig{
				BaseURL:   server.URL,
				AuthToken: c.Token,
			})

			// Far below any host's or container's memory, so it's the limit
			const memoryLimit = 1 << 20
			o := NewOrchestrator(tt.config, r, tt.gracePeriod, memoryLimit)
			err := o.Run(ctx)

			if tt.wantError != "" {
				assert.Check(t, cmp.ErrorContains(err, tt.wantError))
			} else {
				assert.NilError(t, err)
			}

			assert.Check(t, cmp.DeepEqual(runnerAPI.TaskUnclaims(), tt.wantTaskUnclaims))
			assert.Check(t, cmp.DeepEqual(runnerAPI.TaskEvents(), tt.wantTaskEvents, fakerunnerapi.CmpTaskEvent))
			assert.Check(t, cmp.Len(runnerAPI.Usages(), tt.wantUsages))
			for _, u := range runnerAPI.Usages() {
				assert.Check(t, cmp.Equal(u.MemoryLimitBytes, uint64(memoryLimit)))
			}

			for _, check := range tt.extraChecks {
				check(t)
			}
		})
	}
}

func TestOrchestrator_waitForReadiness(t *testing.T) {
	t.Run("readiness file already present", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(testcontext.Background(), 1*time.Second)
		defer cancel()

		o := Orchestrator{}
		o.config.ReadinessFilePath = filepath.Join(t.TempDir(), "ready")

		f, err := os.Create(o.config.ReadinessFilePath)
		t.Cleanup(func() { assert.NilError(t, f.Close()) })
		assert.NilError(t, err)

		err = o.waitForReadiness(ctx)
		assert.NilError(t, err)
	})

	t.Run("readiness file created later", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(testcontext.Background(), 2*time.Second)
		defer cancel()

		o := Orchestrator{}
		// Test a slash-separated path to ensure the readiness check handles it across different platforms
		o.config.ReadinessFilePath = filepath.ToSlash(filepath.Join(t.TempDir(), "ready"))

		go func() {
			time.Sleep(250 * time.Millisecond)
			f, err := os.Create(o.config.ReadinessFilePath)
			assert.NilError(t, err)
			assert.NilError(t, f.Close())
		}()

		err := o.waitForReadiness(ctx)
		assert.NilError(t, err)
	})

	t.Run("timed out", func(t *testing.T) {
		ctx := testcontext.Background()
		originalTimeout := waitForReadinessTimeout
		waitForReadinessTimeout = 1 * time.Nanosecond
		t.Cleanup(func() { waitForReadinessTimeout = originalTimeout })

		o := Orchestrator{}

		err := o.waitForReadiness(ctx)
		assert.Check(t, cmp.ErrorContains(err, "context deadline exceeded"))
	})
}

func beFakeTaskAgent(t *testing.T) {
	t.Helper()

	assert.Check(t, cmp.Equal(os.Args[2], "_internal"))
	assert.Check(t, cmp.Equal(os.Args[3], "agent-runner"))

	for _, env := range os.Environ() {
		assert.Check(t, !strings.Contains(env, "CIRCLECI_GOAT"),
			"orchestrator configuration shouldn't be in the task environment")
	}

	b, err := io.ReadAll(os.Stdin)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(string(b), "testtoken"), "expected the task token on stdin")

	if os.Getenv("SIMULATE_RUNNING_A_TASK") == "true" {
		time.Sleep(30 * time.Second)
	}

	if os.Getenv("SIMULATE_FATAL_ERROR") == "true" {
		_, _ = os.Stderr.WriteString("fatal!!!")
		os.Exit(1)
	}

	if pidfile := os.Getenv("SIMULATE_A_ZOMBIE_PROCESS"); pidfile != "" {
		pidCmd := "echo $$ >"
		if runtime.GOOS == "windows" {
			// https://stackoverflow.com/a/77115597
			pidCmd = "ps -p $$ | awk 'NR ==2{print $4}' >"
		}
		pidCmd += pidfile + " && sleep 300"
		c := exec.Command(shell(t), "-c", pidCmd) //nolint:gosec // this is a test
		assert.NilError(t, c.Start())
	}

	os.Exit(0)
}

func shell(t *testing.T) string {
	t.Helper()

	if runtime.GOOS == "windows" {
		return "bash.exe"
	}
	return "/bin/sh"
}

func pathEnv(t *testing.T) string {
	t.Helper()

	if runtime.GOOS == "windows" {
		return "%PATH%"
	}
	return "$PATH"
}

func TestOrchestrator_uploadUsage(t *testing.T) {
	originalTimeout := podUsageTimeout
	podUsageTimeout = 100 * time.Millisecond
	t.Cleanup(func() { podUsageTimeout = originalTimeout })

	primary := usage.Usage{
		CPU:              []float64{0.25},
		MemoryBytes:      []uint64{100},
		NetworkBytesRx:   10,
		NetworkBytesTx:   20,
		CPUCount:         1,
		MemoryLimitBytes: 1024,
		Scope:            "container",
	}
	wantPrimary := fakerunnerapi.Usage{
		CPU:              []float64{0.25},
		MemoryBytes:      []uint64{100},
		NetworkBytesRx:   10,
		NetworkBytesTx:   20,
		CPUCount:         1,
		MemoryLimitBytes: 1024,
		Scope:            "container",
		SkipUsageEvent:   true,
	}

	tests := []struct {
		name    string
		sidecar bool
		listen  bool
		answer  string
		early   bool

		want fakerunnerapi.Usage
	}{
		{
			name:    "the pod's usage from the sidecar",
			sidecar: true,
			listen:  true,
			answer: `{"cpu": [1.5], "memory_bytes": [300], "network_bytes_rx": 30, "network_bytes_tx": 40,
				"cpu_count": 2.5, "memory_limit_bytes": 4096, "scope": "pod"}`,
			want: fakerunnerapi.Usage{
				CPU:              []float64{1.5},
				MemoryBytes:      []uint64{300},
				NetworkBytesRx:   30,
				NetworkBytesTx:   40,
				CPUCount:         2.5,
				MemoryLimitBytes: 4096,
				Scope:            "pod",
				SkipUsageEvent:   true,
			},
		},
		{
			name:    "the primary's usage from a malformed answer",
			sidecar: true,
			listen:  true,
			answer:  "{",
			want:    wantPrimary,
		},
		{
			name:    "the primary's usage from an answer without limits",
			sidecar: true,
			listen:  true,
			answer:  `{"cpu": [1.5], "memory_bytes": [300], "scope": "pod"}`,
			want:    wantPrimary,
		},
		{
			name:    "the primary's usage when the sidecar doesn't answer",
			sidecar: true,
			listen:  true,
			want:    wantPrimary,
		},
		{
			name:    "the primary's usage without the socket",
			sidecar: true,
			want:    wantPrimary,
		},
		{
			name: "the primary's usage without a sidecar",
			want: wantPrimary,
		},
		{
			name:    "the primary's usage early, without asking logging sidecar",
			sidecar: true,
			listen:  true,
			answer:  `{"cpu": [1.5], "memory_bytes": [300], "cpu_count": 2.5, "memory_limit_bytes": 4096, "scope": "pod"}`,
			early:   true,
			want:    wantPrimary,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := testcontext.Background()
			c := Config{Token: "testtoken"}
			if tt.sidecar {
				// A short path, as a Unix socket's is limited to 104 bytes on macOS
				dir, err := os.MkdirTemp("", "pod")
				assert.NilError(t, err)
				t.Cleanup(func() { _ = os.RemoveAll(dir) })
				c.ReadinessFilePath = filepath.Join(dir, "ready")
				if tt.listen {
					serveUsage(t, filepath.Join(dir, podUsageSocket), tt.answer)
				}
			}
			runnerAPI := fakerunnerapi.New(ctx, []fakerunnerapi.Task{{Token: c.Token}})
			server := httptest.NewServer(runnerAPI)
			t.Cleanup(server.Close)
			o := NewOrchestrator(c, runner.NewClient(runner.ClientConfig{BaseURL: server.URL, AuthToken: c.Token}), 0, 0)

			upload := o.uploadUsage
			if tt.early {
				upload = o.uploadEarlyUsage
			}
			err := upload(ctx, primary)
			assert.NilError(t, err)
			assert.Check(t, cmp.DeepEqual(runnerAPI.Usages(), []fakerunnerapi.Usage{tt.want}))
		})
	}
}

// serveUsage answers the first connection to the socket at path, as the logging sidecar
// does. Without an answer, it holds the connection open until the test ends.
func serveUsage(t *testing.T, path, answer string) {
	t.Helper()
	l, err := net.Listen("unix", path)
	assert.NilError(t, err)
	t.Cleanup(func() { _ = l.Close() })

	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		_, _ = conn.Write([]byte(answer))
		if answer == "" {
			<-t.Context().Done()
		}
		_ = conn.Close()
	}()
}
