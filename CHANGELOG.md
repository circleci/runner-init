# CircleCI Runner Init Changelog

This document serves to keep track of all changes made to the Runner init images and agents. Please follow the guidelines below while adding an entry:

- Each code change that is not related to tests or CI/CD should have its own entry under the `Edge` section.
- Every entry should include the pull request number associated with the change.
- Internal changes with no visible or functional impact on users should be marked as 'Internal'.

By following these guidelines, we can easily determine which changes should be included in the public changelog located at [https://circleci.com/changelog/runner/](https://circleci.com/changelog/runner/). Thank you for your contribution!

## Edge

- [#391](https://github.com/circleci/runner-init/pull/391) Upload the task's usage early when it may soon run out of memory, so a task killed for it still has its usage. A check every second compares its memory in use with its limit, and reads its memory pressure, and early uploads are at least 5 minutes apart.
- [#391](https://github.com/circleci/runner-init/pull/391) Report the task's usage with the memory limit from `CIRCLECI_GOAT_MEMORY_LIMIT`, which container-agent sets to the task container's limit, or to its node's allocatable memory when it has none.
- [#386](https://github.com/circleci/runner-init/pull/386) Report the primary container's usage with the scope `container`, rather than `primary`.
- [#384](https://github.com/circleci/runner-init/pull/384) Upload the task's CPU, memory and network usage, with its limits, when the task ends and `enable_usage` is set.
- [#383](https://github.com/circleci/runner-init/pull/383) [INTERNAL] Copy the container agent's `usage` package into `internal/usage`. Its `Collector` samples a container's CPU and memory use and limits.
- [#307](https://github.com/circleci/runner-init/pull/307) [INTERNAL] Fix goroutine in orchestrator that could leak after the task agent returned an error, by returning early instead of also sending a trailing `nil` to the result channel.
- [#300](https://github.com/circleci/runner-init/pull/300) [INTERNAL] Fix task agent error messages to include stderr content. Changed error handling to use `%v` format verb when generating error messages for task events, ensuring stderr output from failed task agents is properly captured and displayed.
- [#242](https://github.com/circleci/runner-init/pull/242) [INTERNAL] Bump `ex` and migrate from `o11y.Config` to `o11y.OtelConfig`.
- [#235](https://github.com/circleci/runner-init/pull/235) Decrease runner API request timeout and add correlation string to requests.
- [#174](https://github.com/circleci/runner-init/pull/174) Add support for a custom entrypoint override.
- [#224](https://github.com/circleci/runner-init/pull/224) Record and log timings in orchestrator init function.
- [#212](https://github.com/circleci/runner-init/pull/212) Fix child process cleanup on Windows using job objects. This ensures that child processes are destroyed when the parent process (task-agent) terminates.
- [#197](https://github.com/circleci/runner-init/pull/197) Fix `%PATH%` on Windows by using the OS-specific path list separator.
- [#133](https://github.com/circleci/runner-init/pull/133) Don't re-handle task errors. If GOAT handles a task error (either with an infra-fail or retry), don't exit with a nonzero status code. Doing so causes container agent to overwrite the original error message in the UI.
- [#98](https://github.com/circleci/runner-init/pull/98) [INTERNAL] A small refactor to the builds and Dockerfiles in preparation for adding Windows support.
- [#96](https://github.com/circleci/runner-init/pull/96) [INTERNAL] Introduce initial support for Windows containers. Additional follow-up work is needed to fully support Windows, including the implementation of a smoke test and supporting service containers on Windows, which is a known limitation at this time.
- [#97](https://github.com/circleci/runner-init/pull/97) Add timeout for the "wait-for-readiness" check on startup. This is so that GOAT doesn't wait indefinitely if there's a problem, ensuring a timely reaping of the task pod.
- [#89](https://github.com/circleci/runner-init/pull/89) [INTERNAL] Add an option to wait for a readiness file, which is used via a shared volume to signal the readiness of all containers in the task pod.
- [#71](https://github.com/circleci/runner-init/pull/71) [INTERNAL] Bump `ex` to `v1.0.12715-ada3e6b` and Go to `1.23`, which also required a bump in `golangci-lint` to `1.62.0` and addressing new lint errors that came along with that.
- [#54](https://github.com/circleci/runner-init/pull/54) [INTERNAL] Forward signals from the task orchestrator (PID 1) to the custom command.
- [#48](https://github.com/circleci/runner-init/pull/48) [INTERNAL] Supplement task agent errors with stderr and an action to check logs.
- [#43](https://github.com/circleci/runner-init/pull/43) [INTERNAL] Don't exit with an error if the orchestrator has been interrupted.
- [#42](https://github.com/circleci/runner-init/pull/42) [INTERNAL] Correctly configure user's home directory when switching users to execute task-agent.
- [#39](https://github.com/circleci/runner-init/pull/39) [INTERNAL] Fix `init` command matching on startup 
- [#37](https://github.com/circleci/runner-init/pull/37) [INTERNAL] Refactored command execution structure within the orchestrator and ensured cleanup of the child process group spawned by the task agent.
- [#36](https://github.com/circleci/runner-init/pull/36) [INTERNAL] Integrate the runner API client in the task orchestrator. This enables retrying or reporting infrastructure failures as appropriate.
- [#33](https://github.com/circleci/runner-init/pull/33) [INTERNAL] Start signing the init images and manifests using [Cosign](https://docs.sigstore.dev/about/overview/).
- [#32](https://github.com/circleci/runner-init/pull/32) [INTERNAL] Implement an HTTP client for the runner API to allow the orchestrator to retry or fail tasks directly in the future.
- [#31](https://github.com/circleci/runner-init/pull/31) [INTERNAL] Wait on the task context finishing to stop the process reaper since the parent context can get cancelled first.
- [#30](https://github.com/circleci/runner-init/pull/30) [INTERNAL] Add init-like behaviour (reaping child subprocesses to prevent them from becoming zombie processes) to the task orchestrator.
- [#28](https://github.com/circleci/runner-init/pull/28) [INTERNAL] Pass orchestrator configuration through an environment variable from a Kubernetes Secret. This variable is stripped from the environment that is passed to the task agent command to prevent token leakage in the task environment.
- [#27](https://github.com/circleci/runner-init/pull/27) [INTERNAL] Handle shutdown of a task with a termination grace period.
- [#25](https://github.com/circleci/runner-init/pull/25) [INTERNAL] Implement the ability to execute a task and a custom entrypoint.
- [#24](https://github.com/circleci/runner-init/pull/24) [INTERNAL] Add checksum validation of the task token to help detect transmission errors.
- [#18](https://github.com/circleci/runner-init/pull/18) [INTERNAL] Set up the initial base for orchestrator's `run-task` command. This includes adding a health check server and the configuration required to execute task agent.
- [#17](https://github.com/circleci/runner-init/pull/17) [INTERNAL] Build server images.
- [#16](https://github.com/circleci/runner-init/pull/16) [INTERNAL] Add an acceptance test framework and cases for the init command. In addition, some changes were made to the CLI configuration to account for limitations on positional arguments of the ex test runner.
- [#14](https://github.com/circleci/runner-init/pull/14) [INTERNAL] Implement the init script as a mode of the orchestrator. This allows for the use of scratch for a minimal base image.
- [#13](https://github.com/circleci/runner-init/pull/13) [INTERNAL] Use [GoReleaser](https://goreleaser.com/) for building and pushing the images and manifests.
- [#12](https://github.com/circleci/runner-init/pull/12) [INTERNAL] Use [GoReleaser](https://goreleaser.com/) for building the binaries.
- [#11](https://github.com/circleci/runner-init/pull/11) [INTERNAL] Download task agent binaries directly via the Dockerfile.
- [#10](https://github.com/circleci/runner-init/pull/10) [INTERNAL] Set up linting tools, initiated a changelog, and performed other configurations in preparation for the orchestration agent.
