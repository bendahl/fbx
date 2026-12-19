# FBX — Firecracker Sandbox

FBX is a Go CLI and systemd service for managing local Firecracker microVMs on a Linux KVM host. Respect the architectural decisions and quality requirements in [ARCHITECTURE.md](ARCHITECTURE.md).

## Start each development task

1. Read [STATE.md](STATE.md), [BACKLOG.md](BACKLOG.md) and [ARCHITECTURE.md](ARCHITECTURE.md). Consult [README.md](README.md) for user-facing behavior.
2. Run `git status --short --branch`. Inspect relevant staged and unstaged diffs and recent commits. Preserve the user's work.
3. Check the relevant code and tests against the handover. Use the implementation to establish current behavior and the user's request to determine the intended change. Flag discrepancies that affect the task.
4. Work within the requested scope. During design discussions, wait for explicit implementation approval. If the user requests discussion only, keep proposals in the conversation until they authorize file edits.

## Development stack

- Use Go as specified in `go.mod` and Bash for scripts.
- Prefer the Go standard library and native Go functions over shelling out. Use `go.yaml.in/yaml/v4` for YAML and `golang.org/x/crypto/bcrypt` for password hashing.
- Minimize external dependencies. Explain the need and tradeoffs before introducing a new dependency. Obtain approval first.
- Use `govulncheck` for vulnerability checks. Install it when needed with `go install golang.org/x/vuln/cmd/govulncheck@latest`.

## Coding and testing

- Follow [Effective Go](https://go.dev/doc/effective_go) and the [Go Proverbs](https://go-proverbs.github.io/). Apply SOLID principles through focused packages, small interfaces and explicit dependencies.
- Keep changes focused. Reuse existing validation, configuration types and lifecycle logic. Handle partial failures and retries, especially where operations span the manager and CLI.
- Use the standard library's `flag` package for commands and flags. Follow the established FBX parsing conventions modeled on `github.com/bendahl/tnt` and `github.com/bendahl/represent`.
- Add unit tests alongside new functionality. Cover edge cases, failure paths and regressions. Use Go's standard testing tools. Aim for at least 80% statement coverage.
- Keep unit tests runnable in ordinary Linux containers without root, KVM or a running systemd instance. Make host integration tests explicitly opt-in. Record skipped checks.

## Repository layout

| Location | Responsibility |
| --- | --- |
| `main.go` | Application entry point and top-level command routing |
| `cmd/` | Command implementations, subcommands, flag parsing and user interaction |
| `pkg/` | Reusable logic, with a separate package for each logical module |
| `pkg/manager/` | Control plane, manager API, persistent state, networking and VM supervision |
| `pkg/virtualmachine/` | Client-side VM creation and startup coordination |
| `pkg/images/`, `pkg/disk/` | Image registration and caching, disk import and preparation |
| `pkg/sshclient/` | All SSH invocation, connection options and file transfers |
| `pkg/provisioner/` | Provisioner interfaces and task implementations using the shared SSH client |

Keep user-owned image preparation and provisioning in the CLI. Scope manager operations to the authenticated Unix peer. Launch each VM through the jailer and use its private Firecracker API socket. Preserve the distinction between shared network resources and per-VM resources.

## Verify changes

After code changes, run these checks from the repository root. Review formatting findings and format only files in scope. Resolve defects introduced by the change and rerun affected checks.

```bash
gofmt -l .
go build ./...
go test ./...
go test -cover ./...
go vet ./...
govulncheck ./...
```

For documentation-only changes, check paths, links, examples and consistency with the implementation. Before any authorized commit, complete the full checks above and address findings. Report pre-existing failures and unavailable checks explicitly. Commit or push only when the user explicitly authorizes that action.

## Maintain project memory

Update the relevant files as part of the task while respecting the user's edit scope.

| File | When to update |
| --- | --- |
| [STATE.md](STATE.md) | After meaningful work or before handing off unfinished work. Replace stale progress, verification results and next steps. |
| [BACKLOG.md](BACKLOG.md) | When work is identified, agreed, deferred or completed. Follow the status rules in that file. |
| [ARCHITECTURE.md](ARCHITECTURE.md) | When implemented components, interfaces, decisions, trust boundaries or resource lifecycles change. |
| [README.md](README.md) | When installation, configuration, commands or observable behavior change. |
| `AGENTS.md` | Only when the user explicitly requests changes to these instructions. |

Keep the handover short enough to read at the start of every session. Record relevant files, decisions, reproducible findings, checks run, blockers and the next concrete step. Link backlog IDs instead of duplicating issue descriptions. Use Git for history. Avoid copying chat transcripts, credentials, secrets, private keys or machine-specific sensitive details into tracked files.

Before finishing, review `git diff` and `git status --short`, including new files. Summarize what changed, what was verified and what remains open. A backlog entry or handover suggestion alone never authorizes implementation.

## Information Security and Sensitive Data

Treat all repository content as potentially public.

### Sensitive information

Never persist sensitive information in repository files, including
documentation, source code, examples, tests, commit messages and
project state files.

Sensitive information includes, but is not limited to:

- Passwords and password hashes
- API keys, access tokens and authentication cookies
- SSH private keys and cryptographic secrets
- Database credentials and connection strings containing credentials
- Cloud provider credentials
- Kubernetes credentials and kubeconfig contents
- WireGuard private keys
- Environment variable values containing secrets
- Personally identifiable information
- Confidential infrastructure details

### Documentation and project state

- Sanitize all command output, logs, stack traces and error messages
  before including them in documentation.
- Summarize debugging findings instead of copying raw terminal output.
- Replace sensitive values with descriptive placeholders.
- Use fictional hostnames, usernames and example IP addresses.
- Document the purpose and source of a credential without recording
  its value.
- Never copy the contents of credential files into documentation.
- When uncertain whether information is sensitive, omit it.

### Handling secrets

- Prefer references to environment variables or secret management
  systems over literal credentials.
- Avoid accessing credential files unless explicitly required
  for the authorized task.
- Never expose secrets through diagnostic output or test fixtures.
- If sensitive information is discovered in tracked files, notify
  the user without reproducing the sensitive value.

### Before completing a task

- Review all changed and newly created files for accidental
  disclosure of sensitive information.
- Pay particular attention to STATE.md, BACKLOG.md, configuration
  examples and captured command output.
- Resolve accidental disclosures introduced during the current
  task before completing it.