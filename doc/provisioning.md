# Provisioning

[Documentation index](README.md)

FBX uses cloud-init at first boot to configure the guest account, SSH key and
network. Separate YAML taskfiles run later over SSH to install tools, execute
scripts and transfer files. Provisioning runs from the regular-user CLI.

## Provision one VM

```bash
# Preview task order and actions locally, without a manager or a running VM.
fbx vm provision dev-one tasks.yaml --plan

# Run the taskfile against an existing running VM.
fbx vm provision dev-one tasks.yaml

# Prompt once for the guest sudo password if any task needs become: true.
fbx vm provision dev-one tasks.yaml --ask-become-pass

# -K is the short form; --identity selects a private key instead of SSH defaults.
fbx vm provision dev-one tasks.yaml -K --identity "$HOME/.ssh/id_ed25519"
```

The VM must already exist and be running for execution. FBX waits up to 30
seconds for SSH, then runs the ordered tasks and streams their output. Each task
is labelled with its name and `become` setting. The first failure stops the
taskfile; earlier guest changes remain applied. Repeating provisioning reruns
all tasks, so write tasks to tolerate retries where appropriate.

## Taskfile format

Save this example as `tasks.yaml`. Before execution, create the referenced
`setup.sh` script and `files/` directory next to it; `--plan` can preview it
without those sources or a guest.

```yaml
# Each task needs a name and exactly one of bash, script, cp or download.
tasks:
  - name: Inspect the guest
    bash:
      commands:
        - hostname
        - id

  - name: Install development packages
    become: true # Run as root using guest sudo; use -K to supply the password.
    bash:
      commands:
        - |
          # A multiline block runs in one Bash process, stopping on failure.
          apt-get update
          apt-get install -y git curl

  - name: Run a local setup script in the guest
    script:
      scripts:
        - ./setup.sh # Host path relative to this taskfile.
      target_dir: /tmp # Guest staging parent; must be writable by the SSH user.
      cleanup: true # Default: remove the staged files, including after failure.

  - name: Upload project files
    cp:
      from: ./files # Host path relative to this taskfile.
      to: ./workspace # Guest path relative to the SSH user's home.
      recursive: true # Required when the source is a directory.

  - name: Download the workspace
    download:
      from: ./workspace # Guest path relative to the SSH user's home.
      to: ./downloads # Host path relative to this taskfile.
      recursive: true
```

Files must contain one YAML document with a nonempty top-level `tasks` list.
Unknown fields, missing names, blank commands or paths, and multiple
provisioners in one task are rejected. Inline tasks inside a VM definition are
unsupported; use the VM's `taskfiles` list instead.

## Bash commands

`bash.commands` is an ordered, nonempty list of command blocks. Each block runs
through `bash -e` in its own process. Put commands that share shell variables
or a working directory in one multiline block. Command blocks are staged
temporarily under the guest's `/tmp` and removed afterward.

```yaml
tasks:
  - name: Create a workspace
    bash:
      commands:
        - |
          # Keep directory changes and dependent commands in the same block.
          mkdir -p "$HOME/workspace"
          cd "$HOME/workspace"
          printf 'Workspace ready\n'
```

## Host scripts

`script.scripts` lists host files to upload and execute sequentially. Scripts
must be regular files and need an appropriate shebang. For the `setup.sh`
referenced above:

```bash
#!/usr/bin/env bash
# Save as setup.sh next to tasks.yaml; FBX uploads it with executable permissions.
set -euo pipefail
mkdir -p "$HOME/workspace"
```

`target_dir` defaults to `/tmp` and must be an absolute guest directory writable
by the SSH user. FBX creates a private staging subdirectory there. `cleanup`
defaults to `true`; set it to `false` to retain staged scripts and print their
directory for inspection. `become: true` also works with script tasks; staging
still happens as the SSH user before sudo executes the script.

## Uploads and downloads

| Field | `cp` | `download` |
| --- | --- | --- |
| `from` | Host source. | Guest source. |
| `to` | Guest destination. | Host destination. |
| `recursive` | Required for a directory; defaults to false. | Required for a directory; defaults to false. |

Host paths resolve relative to the taskfile directory unless absolute. Guest
paths resolve relative to the guest SSH user's home unless absolute. If the
destination already exists as a directory, the source is copied beneath it by
basename. Prepare parent directories as needed. Recursive copies skip symlinks.
Transfers run as the SSH user and reject `become: true`.

```yaml
tasks:
  - name: Upload one configuration file
    cp:
      from: ./editor.conf # Host file beside the taskfile.
      to: .editor.conf # Guest home; recursive defaults to false.

  - name: Download the guest shell configuration
    download:
      from: .bashrc # Guest home.
      to: ./guest.bashrc # Host file beside the taskfile.
```

## Guest sudo and SSH authentication

`become` defaults to false and is supported for Bash and script tasks only.
With `--ask-become-pass` (`-K`), FBX prompts through the host terminal once per
taskfile invocation if it contains elevated tasks. Use the guest sudo password
displayed when the VM disk was first created. Without the flag, elevated tasks
use noninteractive sudo and fail if guest policy requires a password.

SSH uses the configured guest username and VM IP, with OpenSSH keys or ssh-agent.
Use `--identity` for an explicit private login key. FBX verifies the server's
injected host key strictly using the immutable VM alias and your
`~/.ssh/known_hosts`. Provisioning checks the saved public metadata and managed
entry before prompting for sudo credentials or sending task data. A missing or
conflicting identity fails; retry create/start to repair missing registration,
and resolve conflicts explicitly. Provisioning itself leaves trust unchanged.
SSH config files and global known-hosts files are ignored, automatic host-key
updates and agent forwarding are disabled. See
[SSH host identity](vm.md#ssh-host-identity).

## Ordered taskfiles in a stack

Add a `taskfiles` list alongside a VM's image and other settings in the stack:

```yaml
# A VM-only stack can reference an image already registered to your account.
vm:
  dev-one:
    image: debian:13
    ssh_pubkey: '' # Paste your public key here before creating a new VM.
    taskfiles:
      - tasks/setup.yaml # First; paths are relative to the stack file.
      - tasks/apps.yaml # Second; an absolute path is also accepted.
```

```bash
# Preview referenced taskfiles without contacting the manager or guest.
fbx stack provision -f machines.yaml --plan

# Run them against the stack's existing running VMs.
fbx stack provision -f machines.yaml -K

# Create, start and then provision the stack.
fbx stack start -f machines.yaml --provision -K
```

Taskfile paths resolve from the stack file's directory. Within each taskfile,
host script and transfer paths resolve from that taskfile's own directory.
VMs are processed alphabetically and their files run in listed order, including
duplicates. Omitted or empty lists skip that VM; blank path entries fail.
A failed file stops that VM's remaining files while other VMs are still
attempted. Missing/stopped VMs and unreadable or invalid taskfiles are errors.

References are read from the stack file each time and are not saved as part of
the manager's VM definition. No provisioning history is recorded. In a stack,
`-K` can prompt separately for each taskfile that needs sudo. Both stack
provisioning commands accept `--identity`; on `stack start`, provisioning flags
require `--provision`. See [stack management](stack.md#add-provisioning) for
creation/startup failure behavior.

## Repository examples

Run from the repository root:

```bash
# Preview all four provisioner types before choosing host paths to copy.
fbx vm provision dev-one examples/tasks/tasks.example.yaml --plan

# Apply after reviewing and adapting the example paths.
fbx vm provision dev-one examples/tasks/tasks.example.yaml -K
```

See the [task walkthrough](../examples/tasks/README.md),
[development setup taskfile](../examples/dev-sandbox/provisioner.yaml) and
[file-copy taskfile](../examples/dev-sandbox/provisioner-cp.yaml). Review the
referenced scripts and files before execution.
