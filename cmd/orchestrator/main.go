package main

import (
	"context"
	"errors"
	"fmt"
	"log" //nolint:depguard // a non-O11y log is allowed for a top-level fatal exit
	"os"
	"strings"
	"time"

	"github.com/alecthomas/kong"
	"github.com/circleci/ex/httpserver/healthcheck"
	"github.com/circleci/ex/o11y"
	"github.com/circleci/ex/system"
	"github.com/circleci/ex/termination"
	"github.com/circleci/ex/testing/testrand"

	"github.com/circleci/runner-init/clients/runner"
	"github.com/circleci/runner-init/cmd"
	"github.com/circleci/runner-init/cmd/setup"
	initialize "github.com/circleci/runner-init/init"
	"github.com/circleci/runner-init/task"
	"github.com/circleci/runner-init/task/entrypoint"
	"github.com/circleci/runner-init/task/taskerrors"
)

type cli struct {
	Version kong.VersionFlag `short:"v" help:"Print version information and quit."`

	Init     initCmd     `cmd:"" name:"init" default:"withargs"`
	Override overrideCmd `cmd:"" name:"override"`
	RunTask  runTaskCmd  `cmd:"" name:"run-task"`

	ShutdownDelay time.Duration `default:"0s" help:"Delay shutdown by this amount."`
}

type initCmd struct {
	Source      string `arg:"" env:"SOURCE" type:"path" default:"/" help:"Path where to copy the agent binaries from."`
	Destination string `arg:"" env:"DESTINATION" type:"path" default:"/opt/circleci/bin" help:"Path where to copy the agent binaries to."`
}

type overrideCmd struct {
	Entrypoint []string `help:"Custom init process to execute as PID 1, overriding orchestrator. Must accept and execute the orchestrator command/arguments (e.g., exec \"$@\"), propagate signals, and handle standard init responsibilities like reaping zombie processes."`

	runTaskCmd
}

type runTaskCmd struct {
	TerminationGracePeriod time.Duration `default:"10s" help:"How long the agent will wait for the task to complete if interrupted."`
	HealthCheckAddr        string        `default:":7623" help:"Address for the health check API to listen on."`
	MemoryLimit            uint64        `help:"The primary container's memory limit in bytes, to report with its usage."`

	// Task environment configuration should be injected through a Kubernetes Secret
	Config task.Config `required:"" hidden:"-"`
}

func main() {
	err := run(cmd.Version, cmd.Date)
	if err != nil &&
		!errors.Is(err, termination.ErrTerminated) &&
		!errors.As(err, &taskerrors.HandledError{}) {
		log.Fatal(err)
	}
}

func run(version, date string) (err error) {
	cli := cli{}
	kongCtx := kong.Parse(&cli,
		kong.DefaultEnvars("CIRCLECI_GOAT"),
		kong.Vars{
			"version": fmt.Sprintf("%s version %s (built %s)", "runner-init", version, date),
		})

	ctx, o11yCleanup, err := setup.O11y(version)
	if err != nil {
		return err
	}
	defer o11yCleanup(ctx)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	o11y.Log(ctx, "starting orchestrator",
		o11y.Field("version", version),
		o11y.Field("date", date),
	)

	sys := system.New()
	defer sys.Cleanup(ctx)

	switch kongCtx.Command() {
	case "init":
		fallthrough
	case "init <source> <destination>":
		c := cli.Init
		sys.AddService(func(_ context.Context) error {
			defer cancel()
			return initialize.Run(ctx, c.Source, c.Destination)
		})

	case "override":
		ep := entrypoint.New(cli.Override.Entrypoint)
		sys.AddService(func(ctx context.Context) error {
			defer cancel()
			return ep.Run(ctx)
		})

	case "run-task":
		orchestrator, err := runSetup(ctx, cli, version, sys)
		if err != nil {
			return err
		}

		sys.AddService(func(ctx context.Context) error {
			defer cancel()
			return orchestrator.Run(ctx)
		})
	}

	return sys.Run(ctx, cli.ShutdownDelay)
}

func runSetup(ctx context.Context, cli cli, version string, sys *system.System) (Runner, error) {
	c := cli.RunTask
	// Strip the orchestrator configuration from the environment
	_ = os.Unsetenv("CIRCLECI_GOAT_CONFIG")

	if err := cmd.UpdateDefaultTransport(ctx); err != nil {
		return nil, fmt.Errorf("failed to load rootcerts: %w", err)
	}

	r := runner.NewClient(runner.ClientConfig{
		BaseURL:   c.Config.RunnerAPIBaseURL,
		AuthToken: c.Config.Token,
		Info: runner.Info{
			AgentVersion: version,
			Correlation:  correlation(),
		},
	})

	o := task.NewOrchestrator(c.Config, r, c.TerminationGracePeriod, c.MemoryLimit)

	sys.AddHealthCheck(o)

	if _, err := healthcheck.Load(ctx, c.HealthCheckAddr, sys); err != nil {
		return nil, fmt.Errorf("failed to load health check API: %w", err)
	}

	return o, nil
}

// correlation returns a unique-ish string to correlate API requests and logs.
// We prefer the Pod name, which we currently get via the hostname since we don't inject it into the task
// environment yet. However, hostname is not fully reliable (it can be overridden in the Pod spec, or some
// providers may not set it to the Pod name), so we fall back to a pseudo-random hex string if needed.
func correlation() string {
	hostname, _ := os.Hostname()
	if strings.HasPrefix(hostname, "ccita-") {
		return hostname
	}
	return testrand.Hex(8)
}

type Runner interface {
	Run(ctx context.Context) error
}
