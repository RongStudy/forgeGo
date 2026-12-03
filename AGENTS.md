# AGENTS.md — Forge + Toolkit Engineering Instructions

> This document defines the mandatory engineering constraints and implementation rules for AI Coding Agents working in this repository.
>
> It is the primary repository-level instruction document. Before inspecting or modifying code, every agent MUST read this file and the following design documents:
>
> - [`docs/DESIGN.md`](docs/DESIGN.md)
> - [`docs/TOOLKIT_DESIGN.md`](docs/TOOLKIT_DESIGN.md)
> - [`docs/FORGE_DESIGN.md`](docs/FORGE_DESIGN.md)
>
> These instructions apply to implementation, refactoring, testing, documentation, code review, and remediation tasks.
>
> Higher-priority system, platform, and developer instructions always take precedence over repository instructions. Within the repository, do not silently override these requirements.

---

# 1. Project Mission

Build a reusable, long-term-maintainable Go backend infrastructure consisting of two independent but integratable parts.

## 1.1 Toolkit

Toolkit is an independent collection of reusable Go infrastructure packages.

Its responsibilities include:

- Configuration loading and validation.
- Structured logging.
- Database connectivity.
- Redis connectivity.
- HTTP client functionality.
- Other reusable infrastructure components defined by the design documents.

Toolkit packages MUST be independently usable without depending on Forge.

## 1.2 Forge

Forge is a Go application framework built on Gin.

Its responsibilities include:

- Application construction and configuration.
- Module registration and dependency resolution.
- Application lifecycle management.
- Configuration integration.
- Framework-level component integration.
- HTTP server lifecycle management.
- Health checks and graceful shutdown.

Forge may depend on Toolkit, but Toolkit MUST NOT depend on Forge.

## 1.3 Delivery Model

Both Toolkit and Forge MUST be delivered as Go libraries and packages.

Business applications MUST be able to:

- Import the required Go packages through Go Modules.
- Configure the required components.
- Register the required Forge modules.
- Write business code directly.

The project MUST NOT require users to download a Forge executable or use a Forge-specific CLI.

---

# 2. Instruction Priority and Change Control

When working on this repository, follow this priority order:

1. System, platform, and developer instructions.
2. This `AGENTS.md`.
3. The applicable design documents.
4. The current phase requirements and acceptance criteria.
5. Explicit task-specific user instructions.

If two repository requirements conflict:

1. Identify the exact conflicting requirements.
2. Explain the practical consequences.
3. Check whether the design documents already define the intended behavior.
4. Prefer the smallest change that preserves the project's established architecture.
5. Document the conflict and proposed resolution before making a significant architectural change.

Do not silently change product requirements, public APIs, architectural boundaries, or established compatibility guarantees.

A task-specific instruction MUST NOT be interpreted as permission to violate unrelated project-wide constraints.

---

# 3. Non-Negotiable Product Requirements

The following requirements MUST NOT be violated.

## 3.1 Go Version Requirements

- Every Go Module in this repository MUST declare `go 1.26.0` in its `go.mod`.
- Go 1.26.0 is the minimum supported Go version.
- The primary development, CI, and release build toolchain MUST use Go `1.26.11`.
- The root module SHOULD declare `toolchain go1.26.11`.
- Minimum-version CI MUST use Go `1.26.0` and execute `make check-min-go`.
- Every future standalone Go Module MUST independently declare `go 1.26.0`.
- New dependencies MUST support Go 1.26.
- Dependencies requiring Go 1.27 or newer MUST NOT be introduced.
- Do not automatically raise the Go directive or toolchain version when upgrading dependencies.
- If a version change is genuinely required, update the design documents, CI configuration, and development environment first.

At the beginning of each implementation task:

1. Execute `go version`.
2. Inspect all existing `go.mod` files.
3. Verify dependency compatibility.
4. Record the actual Go toolchain version in the implementation report.

Never claim Go 1.26 compatibility based only on source inspection.

## 3.2 No Forge CLI

- Do NOT develop a Forge CLI.
- Do NOT create a Forge command-line executable.
- Do NOT implement commands such as `forge init`, `forge dev`, or `forge build`.
- Do NOT introduce a separate Forge binary as a required deliverable.
- Do NOT require business applications to download a Forge executable.

Deliverables are limited to Go packages, documentation, tests, and reusable example templates.

## 3.3 Source Hot Reloading

Source-code hot reloading belongs to the development workflow.

- Use tools such as Air for source watching, compilation, and process restarting.
- Do NOT implement a source-code compilation daemon inside Forge Runtime.
- Provide `.air.toml` and Makefile examples where appropriate.

## 3.4 Configuration Hot Reloading

Configuration hot reloading is development-only.

- Its implementation MUST reside in development-specific packages.
- Use `//go:build dev` and `//go:build !dev` to separate development and production implementations.
- Production builds MUST NOT contain development-only watcher implementations.
- Production builds MUST NOT import `fsnotify` through the production configuration watcher path.
- Production builds MUST NOT contain configuration watcher goroutines or filesystem watching operations.

## 3.5 Configuration Architecture

Configuration MUST be split by functional responsibility.

Examples:

- `app.toml`
- `server.toml`
- `logger.toml`
- `database.toml`
- `redis.toml`

Do NOT consolidate all configuration into one large configuration file.

Development, test, and production configurations MUST be separated.

Forge builds without the `dev` tag MUST reject the `development` environment before loading configuration. They MUST NOT load development configuration files.

## 3.6 Logger Requirements

The Logger MUST support:

- TRACE
- DEBUG
- INFO
- WARN
- ERROR

Minimum-level filtering MUST follow:

`eventLevel >= minLevel`

An event MUST be emitted only when its level is greater than or equal to the configured minimum level.

Required semantics:

- `min_level = debug`: DEBUG, TRACE, INFO, WARN, and ERROR are emitted.
- `min_level = trace`: TRACE, INFO, WARN, and ERROR are emitted; DEBUG is filtered out.

Do not collapse TRACE into DEBUG.

## 3.7 Component Initialization

- Components MUST be explicitly imported and registered.
- Component enablement MUST be controlled through configuration.
- Disabled components MUST NOT establish external connections.
- Disabled components MUST NOT start background tasks.
- Components MUST have clear resource ownership and cleanup paths.

Do NOT use global singletons as the default architecture.

Do NOT use implicit component registration through `init()`.

## 3.8 Third-Party Integrations

Do NOT unnecessarily reimplement mature libraries.

Examples include:

- Gin
- GORM
- go-redis
- Database drivers
- Standard Go HTTP functionality

Preserve and expose necessary native objects so users can access the underlying libraries when needed.

Do not copy the entire third-party API into Forge or Toolkit.

## 3.9 Error and Process Management

Library code MUST NOT call the following for ordinary errors:

- `log.Fatal`
- `os.Exit`
- `panic`

Do not terminate the host application process from a reusable library.

Fatal logging APIs, if provided, MUST NOT unconditionally terminate the process.

## 3.10 Resource Ownership

Every resource created by the framework or toolkit MUST have an explicit ownership and cleanup path.

This includes:

- Network connections.
- Database connections and pools.
- Redis clients.
- File handles.
- Goroutines.
- Timers.
- Watchers.
- HTTP servers.
- Log writers.
- Background maintenance tasks.

Do NOT introduce resources that cannot be stopped or closed deterministically.

## 3.11 Scope Control

Do NOT prematurely implement non-first-phase features, including:

- Microservice registries.
- Distributed service discovery.
- Plugin systems.
- Distributed transactions.
- Complex dependency injection containers.
- Reflection-based automatic dependency injection.
- Other infrastructure not required by the current design phase.

Keep implementation aligned with the approved design documents.

---

# 4. Mandatory Pre-Implementation Checks

Before modifying code, execute the following workflow.

## 4.1 Repository Inspection

Inspect:

- Existing `go.mod` files.
- Existing source code.
- Module paths.
- Repository structure.
- README and documentation.
- LICENSE.
- `.gitignore`.
- Makefile.
- CI workflows.
- Existing tests.
- Existing user modifications.
- Repository-specific instructions.

Do NOT overwrite or recreate existing repository content without a clear reason.

Preserve:

- Existing Module Paths.
- Existing directories.
- Existing public APIs.
- Existing user code.
- Existing configuration.
- Existing project conventions.

## 4.2 Toolchain and Dependency Inspection

Execute:

```bash
go version
```

Inspect all `go.mod` files and verify:

- Go directive.
- Toolchain directive.
- Dependency versions.
- Go version compatibility.
- Module relationships.

The development and CI baseline MUST be Go `1.26.11`.

All Modules MUST declare `go 1.26.0`.

## 4.3 Design Document Inspection

Read:

- [`docs/DESIGN.md`](docs/DESIGN.md)
- [`docs/TOOLKIT_DESIGN.md`](docs/TOOLKIT_DESIGN.md)
- [`docs/FORGE_DESIGN.md`](docs/FORGE_DESIGN.md)

Identify:

- Existing architecture.
- Current implementation status.
- Requirements already implemented.
- Requirements partially implemented.
- Missing requirements.
- Conflicts between implementation and design.

Do not assume that the repository is empty or that previous implementation work is disposable.

## 4.4 Implementation Planning

Before coding:

1. Summarize the current repository state.
2. Identify gaps against the design documents.
3. Identify affected packages and dependencies.
4. Create a task-specific implementation plan.
5. Define acceptance criteria.
6. Identify testing requirements.
7. Identify risks and compatibility concerns.

Do not begin a large implementation before presenting the plan.

## 4.5 Empty Repository Handling

If the repository is genuinely empty:

- Create the minimum required directory structure.
- Initialize the Go Module.
- Use `example.com/forgekit` as the explicit placeholder Module Path.
- Clearly document that the Module Path must be replaced before publication.
- Do not guess the user's GitHub account or publication domain.

---

# 5. Implementation Phases

Implementation MUST follow the phase order defined below unless the user explicitly approves a different sequence.

Do not implement unrelated later-phase features merely because they appear convenient.

Each phase MUST be independently testable and deliver a working increment.

## Phase 0: Engineering Baseline

Requirements:

- Establish the directory structure.
- Create the minimum Go Module.
- Add README.
- Add LICENSE placeholder documentation without fabricating copyright ownership.
- Add `.gitignore`.
- Add Makefile.
- Add documentation index.
- Establish CI.

CI MUST cover:

- Formatting.
- `go vet`.
- Unit tests.
- Race detection.
- Development-tag tests.
- Production builds.
- Development builds.

Acceptance criteria:

- The empty project builds successfully.
- `go test ./...` passes.
- `go build ./...` passes.
- CI configuration is executable and produces verifiable results.

## Phase 1: Toolkit Config

Implement:

- Multi-file TOML loading.
- Base configuration.
- Environment overlays.
- Environment variables.
- Programmatic overrides.
- Explicit configuration precedence.
- Strict field validation.
- Cross-component configuration validation.
- Sensitive-value redaction.
- Read-only configuration snapshots.
- Snapshot versioning.

Do NOT introduce a persistent `fsnotify` watcher in this phase.

Acceptance criteria:

- Multi-file loading tests pass.
- Override precedence tests pass.
- Unknown-field tests pass.
- Invalid TOML tests pass.
- Required-field validation tests pass.
- Cross-component validation tests pass.
- Sensitive-value redaction tests pass.
- Snapshot immutability and versioning tests pass.

## Phase 2: Toolkit Logger

Implement:

- TRACE, DEBUG, INFO, WARN, and ERROR.
- Strict minimum-level filtering.
- Zap integration using a custom Trace LevelEnabler/Core or an equivalent correct implementation.
- Console and JSON formats.
- stdout, stderr, file, and both output modes.
- Structured fields.
- Sync and Close.
- Toolkit-owned synchronous rotating file writer.

Rotation MUST support:

- File-size rotation.
- Hour-based rotation.
- Day-based rotation.
- Month-based rotation.
- Retention by count and time.
- Synchronous cleanup.
- Synchronous gzip compression.

The rotating file writer MUST NOT create background goroutines.

Do NOT use a log rotation implementation with an internal goroutine that cannot be stopped deterministically.

Do NOT fork Lumberjack.

Compression MUST:

1. Write to a temporary file.
2. Complete compression successfully.
3. Atomically rename the temporary file into its final destination.
4. Preserve the original log file if compression fails.

Maintenance failures MUST NOT silently discard log data.

`Close()` MUST return previously unreported maintenance errors where applicable.

Dynamic log-level updates MUST use atomic operations or an equally safe synchronization mechanism.

Logger fatal APIs MUST NOT unconditionally call `os.Exit`.

Acceptance criteria:

- Complete log-level threshold matrix tests pass.
- Trace encoding tests pass.
- Rotation tests pass.
- Retention tests pass.
- Compression failure tests pass.
- Close and Sync tests pass.
- Concurrent log-level update tests pass.
- Race detector passes.

## Phase 3: Toolkit Database and Redis

### Database

Implement:

- Generic `database/sql` connection-pool management.
- Connection configuration.
- Pool configuration.
- Ping.
- Native database handle access.
- Close.
- Optional MySQL adapter.

Database drivers and ORMs MUST be explicitly selected by the consuming application.

Do NOT force GORM into the core Database package.

### Redis

Implement:

- Single-node Redis support using go-redis.
- Connection pool configuration.
- Ping.
- Native client access.
- Close.

### Shared Requirements

- Disabled components MUST NOT connect.
- Do NOT run schema migrations automatically by default.
- Passwords and DSNs MUST be redacted from logs and errors.
- Resources MUST be closed deterministically.

Acceptance criteria:

- Configuration validation tests pass.
- Disabled-component behavior tests pass.
- Resource cleanup tests pass.
- Optional integration tests are provided.

## Phase 4: Forge Core

Implement:

- App.
- Options.
- Module.
- Registry.
- Dependency Resolver.
- Container.
- Lifecycle.
- Shutdown.
- Health.

Dependency management MUST support:

- Topological dependency ordering.
- Duplicate module detection.
- Missing dependency detection.
- Circular dependency detection.
- Explicit dependency declarations.

Lifecycle management MUST support:

- Initialization.
- Startup.
- Partial startup failure rollback.
- Reverse-order shutdown.
- Idempotent Stop behavior.
- Shutdown timeouts.
- Aggregated errors.
- Explicit handling of conflicts between enabled and unregistered modules.

Do NOT implement reflection-based dependency injection.

Do NOT introduce a global Default App.

### Lifecycle and Concurrency Requirements

Lifecycle correctness is critical.

Explicitly handle:

- Startup cancellation.
- Partial initialization.
- Startup failure rollback.
- Concurrent shutdown requests.
- Shutdown during startup.
- Context cancellation.
- Context deadline expiration.
- Resource cleanup after failure.
- Repeated shutdown calls.
- Error aggregation.

A service lifetime context and a graceful shutdown context MUST have clearly defined and separate responsibilities.

Do not derive a graceful shutdown context from an already-canceled service lifetime context if doing so would prevent cleanup.

Every lifecycle transition MUST be protected against invalid concurrent state changes.

Use deterministic synchronization in lifecycle tests whenever practical.

Acceptance criteria:

- Lifecycle state-machine tests pass.
- Dependency resolution tests pass.
- Failure rollback tests pass.
- Shutdown ordering tests pass.
- Idempotency tests pass.
- Timeout tests pass.
- Concurrent lifecycle tests pass.
- Race detector passes.

## Phase 5: Forge Modules

Implement modules in this order:

1. Logger Module.
2. Gin Module.
3. SQL and GORM Module.
4. Redis Module.

Every module MUST:

- Have its own configuration structure.
- Support configuration decoding and validation.
- Explicitly declare `DependsOn`.
- Implement `Init`, `Start`, and `Stop`.
- Create resources only when `enabled = true`.
- Provide health checks where applicable.
- Expose necessary native objects.

### Gin Module

Use `http.Server` to manage the server lifecycle.

Support:

- ReadHeaderTimeout.
- ReadTimeout.
- WriteTimeout.
- IdleTimeout.
- Graceful shutdown.
- Server error propagation.
- Deterministic cleanup.

Acceptance criteria:

The following examples MUST compile and pass their applicable tests:

- Minimal application.
- Web-only application.
- Web + MySQL.
- Web + SQLite.
- Web + Redis.
- Full application.

External services may be required for integration tests. When unavailable, clearly report which tests were not executed.

## Phase 6: Development-Time Hot Reloading

### Source-Code Hot Reloading

- Provide `.air.toml` examples.
- Provide Makefile examples.
- Use external development tools such as Air.
- Do NOT implement source compilation or process restart management inside Forge Runtime.

### Configuration Hot Reloading

Implement development-only configuration hot reloading under `forge/dev`.

Requirements:

- Only compile with the `dev` build tag.
- Watch configured files and directories.
- Support optional recursive directory watching.
- Support debounce.
- Watch parent directories when necessary.
- Correctly handle atomic rename and file replacement.
- Filter filesystem events against configured targets.
- Reload the complete configuration set after relevant changes.
- Parse, validate, prepare, and commit configuration changes.
- Preserve the previous configuration snapshot when reload fails.

### Production Isolation

Production builds MUST:

- Use the `!dev` implementation.
- NOT import `fsnotify` through the production watcher implementation.
- NOT contain watcher goroutines.
- NOT perform configuration filesystem watching.
- NOT contain source-code compilation or temporary binary management.

Production behavior when configuration hot reload is requested MUST be explicit: either reject the setting with an error or clearly disable it with an appropriate warning.

Do NOT silently start a development watcher in production.

Acceptance criteria:

- `go test -tags=dev ./...` passes.
- Configuration reload success tests pass.
- Configuration reload failure tests pass.
- Previous snapshot preservation tests pass.
- Atomic replacement tests pass.
- Debounce tests pass.
- Production build checks verify watcher isolation.

## Phase 7: Documentation and Examples

Deliver:

- Complete README.
- Toolkit package documentation.
- Forge application quick start.
- Configuration directory documentation.
- Environment-specific configuration examples.
- Air development configuration example.
- Docker deployment example.
- Troubleshooting guide.
- Upgrade and compatibility notes.

Docker examples MUST NOT bundle or require a Forge executable.

Acceptance criteria:

- Documentation code snippets compile.
- New applications can use the framework without a CLI.
- Configuration examples match actual configuration structures.
- Build and execution instructions are reproducible.

---

# 6. Development Standards

## 6.1 Go Code Standards

- Use `make fmt` to run `goimports`.
- Follow Effective Go.
- Follow the repository's lint configuration.
- Ensure public APIs have GoDoc comments.
- Wrap errors with `%w` where appropriate.
- Use stable sentinel errors or typed errors when callers need reliable error inspection.
- Pass `context.Context` as the first argument to potentially blocking I/O operations.
- Do NOT replace caller-provided contexts with `context.Background()` unless creating an explicitly documented application lifecycle root context.
- Do NOT start goroutines without a deterministic termination mechanism.
- Protect shared mutable state with Mutexes, Atomics, or equivalent synchronization.
- Add appropriate race tests for concurrent state changes.
- Avoid unnecessary abstractions.
- Do NOT introduce complex interfaces for hypothetical future implementations when no real second implementation exists.
- Do NOT duplicate third-party APIs unnecessarily.

### Mandatory Lint Rule

After every addition, modification, or deletion of Go source code, including tests:

1. Run `make lint` from the repository root.
2. Ensure the command checks both default and `dev` builds through `.golangci.yml`.
3. Fix all newly introduced diagnostics.
4. Run `make lint` again after corrections.

The final lint result MUST correspond to the latest Go source changes.

Do not report lint success based on a result produced before the last source modification.

## 6.2 Configuration Standards

- Use strict TOML decoding.
- Each component MUST own its configuration structure or section.
- Parsing errors MUST identify the configuration file and field path where possible.
- Sensitive values MUST be redacted from errors and logs.
- Failed configuration reloads MUST NOT overwrite the previous valid snapshot.
- Static configuration and dynamic configuration MUST have clearly defined responsibilities.
- Configuration precedence MUST be deterministic and documented.

## 6.3 Logger Standards

The level ordering MUST be:

`DEBUG < TRACE < INFO < WARN < ERROR < DPANIC < PANIC < FATAL`

Minimum-level filtering MUST follow:

`eventLevel >= min_level`

Do NOT map TRACE to DEBUG.

Do NOT eagerly construct expensive formatted messages before checking whether the log event is enabled.

Filter first, then construct expensive fields where possible.

Never log:

- Passwords.
- Access tokens.
- Refresh tokens.
- Cookies.
- Authorization headers.
- Complete DSNs containing credentials.
- Other sensitive authentication material.

## 6.4 Production Safety

- The default production build MUST NOT use the `dev` build tag.
- `go build ./cmd/server` represents the production build path.
- `go run -tags=dev ./cmd/server` represents the development build path.
- Production builds MUST NOT execute file watchers, source recompilation, or temporary binary management.
- Production builds MUST NOT accidentally include development-only implementations.
- Explicitly validate build-tag separation through tests and build checks.

---

# 7. Mandatory Validation Commands

The primary local development and CI baseline is Go `1.26.11`.

At the beginning of the task:

```bash
go version
```

After relevant implementation changes, run the following commands where applicable:

```bash
make fmt-check
make lint
go vet ./...
go test ./...
go test -race ./...
go test -tags=dev ./...
go test -race -tags=dev ./...
go build ./...
go build -tags=dev ./...
```

Also run the repository's relevant Makefile targets and CI validation scripts.

For minimum Go version compatibility:

```bash
make check-min-go
```

This check MUST run under Go `1.26.0`.

### Validation Rules

- Do NOT claim that a command passed unless it was actually executed.
- Do NOT fabricate test results.
- Do NOT hide failed tests.
- Do NOT mark unexecuted tests as passed.
- Distinguish local test execution from CI execution.
- Report the exact command and actual result.
- If a test cannot run because an external service is unavailable, state the reason.
- Where practical, provide service containers for MySQL and Redis integration tests in CI.
- Fix regressions introduced by the current changes before declaring the task complete.

---

# 8. Mandatory Independent Code Review Policy

Code review is a mandatory stage before committing implementation changes.

The implementation agent MUST NOT be the sole authority responsible for approving its own code.

## 8.1 Required Review Workflow

Before committing code changes:

1. Complete the implementation.
2. Run the relevant tests and validation commands.
3. Run the Independent AI Reviewer.
4. Resolve all confirmed P0, P1, and P2 findings.
5. Use the Remediation Agent when corrections are required.
6. Run the relevant tests again after remediation.
7. Run the Independent AI Reviewer again.
8. Verify the final diff and validation evidence.
9. Commit only when the required review and validation conditions are satisfied.

## 8.2 Independent Reviewer Requirements

The reviewer MUST:

- Operate as an independent role.
- Independently inspect the actual source code.
- Inspect the relevant Git diff.
- Verify previous findings.
- Inspect relevant callers and tests.
- Challenge the implementation's correctness.
- Examine concurrency, lifecycle, resource cleanup, and error propagation.
- Distinguish confirmed defects from speculative concerns.
- Provide file paths, line ranges, evidence, impact, and remediation recommendations.

The reviewer MUST NOT:

- Modify source code.
- Automatically apply fixes.
- Trust the implementation agent's self-assessment.
- Claim tests passed without evidence.
- Approve code solely because the implementation agent reports success.

## 8.3 Remediation Requirements

The remediation agent MUST:

- Independently verify each reported finding.
- Fix the underlying root cause.
- Add or improve regression tests.
- Preserve existing behavior and public APIs unless changes are justified.
- Run relevant validation commands.
- Report unresolved risks and environmental limitations.

Do not blindly apply proposed patches without verifying the actual source.

## 8.4 Severity Policy

Use the following severity levels:

- P0 — Critical.
- P1 — High.
- P2 — Medium.
- P3 — Low.
- INFO — Informational.

All confirmed P0, P1, and P2 findings MUST be resolved before committing.

P3 findings and informational recommendations MUST be evaluated and documented.

Do not downgrade a finding merely to obtain approval.

## 8.5 Reviewer Independence and Context Isolation

Prefer a separate AI session or independent agent context for code review.

The reviewer SHOULD NOT rely exclusively on the implementation conversation.

It MUST independently read:

- The final Git diff.
- The relevant implementation.
- Relevant tests.
- Applicable design documents.
- Actual validation results.

The remediation agent and reviewer MUST remain separate logical roles, even when the same underlying AI model is used.

## 8.6 Review Prompt Locations

See the [AI prompt index](docs/prompt/README.md). Use:

- [Reviewer prompt](docs/prompt/reviewer-prompt.md) for independent incremental or full-repository review and verification after remediation.
- [Remediation prompt](docs/prompt/remediation-prompt.md) for correcting verified findings in a separate role.

This `AGENTS.md` defines the mandatory project-wide policy.

## 8.7 Commit Restrictions

Do NOT commit code when:

- Confirmed P0 findings remain unresolved.
- Confirmed P1 findings remain unresolved.
- Confirmed P2 findings remain unresolved.
- Required validation has failed.
- The final code changes have not been reviewed.
- Test results or review evidence are missing.

If the user explicitly requests a commit despite unresolved findings, explain the risks and obtain explicit authorization before proceeding.

---

# 9. Definition of Done

A task or phase MUST NOT be marked complete unless all applicable requirements below are satisfied.

## 9.1 Functional Completion

- All applicable design requirements are implemented.
- Incomplete requirements are explicitly documented.
- Public APIs have appropriate documentation.
- Examples reflect actual implementation behavior.
- Configuration structures and examples are consistent.

## 9.2 Testing

- Core behavior has automated tests.
- Relevant failure paths have tests.
- Lifecycle and concurrency changes include appropriate regression tests.
- Race Detector reports no newly introduced data races.
- Relevant integration tests have been executed or their limitations documented.

## 9.3 Code Quality

- `gofmt` and `goimports` have been applied.
- The final `make lint` run passed for both default and `dev` builds.
- `go vet` and applicable build checks passed.
- No known unresolved P0, P1, or P2 findings remain.

## 9.4 Architecture

- Production builds exclude development watcher implementations.
- No Forge CLI or additional required Forge executable exists.
- Disabled components do not establish external connections or start background tasks.
- Startup failures correctly roll back acquired resources.
- Normal shutdown correctly closes owned resources.
- Every background goroutine has a deterministic termination path.

## 9.5 Documentation

- README explains Go Module integration.
- Configuration usage is documented.
- Development workflow is documented.
- Production build workflow is documented.
- Known limitations are documented.

## 9.6 Review

- Independent code review has been completed.
- Required findings have been resolved.
- Post-remediation review has been completed when remediation was necessary.
- Review and test evidence are available.

## 9.7 Implementation Report

The final report MUST include:

- Implemented functionality.
- Modified files and their purpose.
- Architectural decisions.
- Directory structure changes.
- Public API changes, if any.
- Commands actually executed.
- Actual test and CI results.
- Code review findings and their resolution status.
- Remaining limitations.
- Incomplete requirements.

Never claim full completion when required work remains.

---

# 10. Agent Working Method

Follow these working rules throughout the project.

## 10.1 Understand Before Modifying

- Read the relevant implementation before changing it.
- Trace callers and dependencies.
- Inspect existing tests.
- Preserve existing user work.
- Avoid unnecessary refactoring.

## 10.2 Incremental Implementation

- Implement in small, independently verifiable increments.
- Complete and test one logical unit before expanding the scope.
- Do not generate large amounts of unverified code.
- Keep each phase aligned with its acceptance criteria.

## 10.3 Research Before Major Decisions

For significant architectural or dependency decisions:

1. Identify the problem.
2. Inspect the current implementation.
3. Research relevant Go or third-party library behavior.
4. Compare alternatives.
5. Explain the trade-offs.
6. Update design documentation when necessary.
7. Implement only after the design decision is clear.

Do not invent library behavior or API capabilities.

## 10.4 Handle Missing Environment Information

Do not block implementation merely because real credentials or service addresses are unavailable.

Use:

- Environment variable placeholders.
- Local development configurations.
- Mock implementations where appropriate.
- Optional integration tests.

Never invent real credentials, production domains, or service endpoints.

## 10.5 Avoid Unnecessary Scope Expansion

Do not:

- Rewrite unrelated packages.
- Change public APIs without justification.
- Introduce unnecessary dependencies.
- Add speculative abstractions.
- Weaken tests or CI.
- Change design requirements without authorization.
- Replace mature dependencies without a concrete reason.

## 10.6 Report Limitations Honestly

When implementation or validation is incomplete:

- State what is incomplete.
- Explain why.
- Identify the remaining work.
- Describe the risk.
- Provide the exact evidence available.

Do not hide limitations behind optimistic completion statements.

---

# 11. Final Delivery Report Template

Every completed implementation task MUST provide a structured report.

Use the following format:

## 1. Task Summary

Describe the requested functionality and implementation outcome.

## 2. Implementation Details

List the implemented features and important design decisions.

## 3. Modified Files

| File | Change | Reason |
|---|---|---|
| `path/to/file.go` | Description | Reason |

## 4. API and Compatibility Impact

Describe:

- New APIs.
- Modified APIs.
- Removed APIs.
- Compatibility implications.

If there are no public API changes, explicitly state so.

## 5. Validation Results

| Check | Result | Evidence |
|---|---|---|
| Go version | PASS / FAIL | Actual version |
| Format | PASS / FAIL / NOT RUN | Command |
| Lint | PASS / FAIL / NOT RUN | Command |
| Vet | PASS / FAIL / NOT RUN | Command |
| Unit tests | PASS / FAIL / NOT RUN | Command |
| Race detector | PASS / FAIL / NOT RUN | Command |
| Development-tag tests | PASS / FAIL / NOT RUN | Command |
| Production build | PASS / FAIL / NOT RUN | Command |
| Development build | PASS / FAIL / NOT RUN | Command |

Use `NOT RUN` whenever a check was not executed.

## 6. Independent Code Review

Report:

- Reviewer verdict.
- Confirmed findings.
- Remediation status.
- Remaining risks.

## 7. Known Limitations

List incomplete features, unverified behavior, and environmental constraints.

## 8. Remaining Tasks

List concrete follow-up work.

## 9. Final Status

Choose one:

- COMPLETE — All applicable acceptance criteria and validation requirements are satisfied.
- PARTIALLY COMPLETE — Implementation exists, but one or more required conditions remain incomplete.
- BLOCKED — Work cannot safely continue without resolving a dependency or design issue.
- NOT STARTED — No implementation has been performed.

Never use COMPLETE when required tests, review, or acceptance criteria remain unsatisfied.

---

# 12. Final Engineering Principle

Forge and Toolkit are intended to be long-term infrastructure libraries.

Correctness, lifecycle safety, explicit ownership, predictable behavior, API stability, and maintainability take precedence over implementation speed.

Prefer a smaller, thoroughly tested implementation over a larger, speculative implementation.

Never confuse code generation with engineering completion.

**Every change must be understandable, testable, reviewable, and safely maintainable.**
