# Provisioning tasks

Run these commands from the repository root. The [example task file](tasks.example.yaml)
defines an ordered top-level `tasks` list using all four provisioners. Preview
the tasks locally with `--plan`.

```bash
fbx vm provision dev-one examples/tasks/tasks.example.yaml --plan
```

Before applying the tasks, replace the example host path for the Vim configuration
with the path to a regular file on your machine. Check that the guest has a
`.bashrc` file. The tasks run in order and stop at the first failure.

1. Run `hostname` and `id` on the guest.
2. Enable IPv4 forwarding in the guest and persist it across reboots.
3. Download the guest's `.bashrc` to the host's `/tmp` directory.
4. Upload the host's Vim configuration to the guest's `.vimrc`.

List running VMs and apply the tasks to the selected VM. The `-K` flag prompts
once for the guest sudo password required by the second task. Each task name
appears after a `>` marker.

```bash
fbx vm list
fbx vm provision dev-one examples/tasks/tasks.example.yaml -K
```
