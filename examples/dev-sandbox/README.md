# Development sandbox

[Install FBX](../../README.md#install-on-the-host) and sign in again after
joining the FBX group. Run the scripts from `examples/dev-sandbox` so their
relative paths resolve correctly.

## Create and provision the VM

1. Review [dev-vm.yaml](dev-vm.yaml). It uses a Debian amd64 image. For an
   arm64 host, choose a compatible arm64 image. Adjust the subnet and guest
   resources for your host. Set `vm.dev-one.ssh_pubkey` to the contents of your
   OpenSSH public key (for example, `~/.ssh/id_ed25519.pub`).
2. Run `./00_start_firecracker.sh` to start the manager. Systemd may require
   authorization.
3. Run `./01_create.sh` to create the YAML infrastructure and start its listed
   VMs with `fbx stack start -f dev-vm.yaml`. To create resources while leaving
   new VMs stopped, use `fbx stack create -f dev-vm.yaml`. The example uses a
   bcrypt hash for a test password. To generate a new sudo password, omit
   `password` before creating the VM.
   FBX displays the generated password once when it creates the disk.
4. Run `./02_provision.sh` and enter the guest sudo password when prompted.
   It uses `fbx stack provision -f dev-vm.yaml --ask-become-pass` to run each
   VM's referenced `taskfiles` in their listed order.
   The [provisioning tasks](provisioner.yaml) run [vm-setup.sh](vm-setup.sh)
   to install development tools. Provisioning files define an ordered top-level
   `tasks` list, with one provisioner per task.

To create, start and provision the stack together, use
`fbx stack start -f dev-vm.yaml --provision --ask-become-pass`. Relative `taskfiles`
paths resolve from `dev-vm.yaml`'s directory; absolute paths are also accepted.
List one or more files under `taskfiles`; each VM runs them from top to bottom.
VMs without taskfiles are skipped. Preview the referenced tasks without a running
VM using `fbx stack provision -f dev-vm.yaml --plan`.

Set `user` in the YAML file before creating the VM to choose a different
guest account. Guest file transfers use paths relative to that account's
home directory. To supply your own password, set `password` to a bcrypt
hash in a private configuration file and pass that file to `fbx stack create -f`
before starting the VM.
You can generate a hash interactively with `mkpasswd -m bcrypt`.

To start already created VMs without running stack creation again, run
`fbx vm start -f dev-vm.yaml`. It reports missing or failed VMs and continues
through all listed names. Supply exactly one of a name, `--all`, or `--file`.

FBX reuses saved settings when you restart a VM. Deleting and recreating
the VM applies a new definition and removes the old writable disk.

## Optional GitHub access

With the GitHub CLI (`gh`) installed on the host, run `./03_add_pubkey.sh`.
It creates a key pair in this directory, signs in to GitHub and replaces
any GitHub SSH keys titled `dev-sandbox`. It also replaces local key files
with that name. Keep the generated private key out of version control.

The [copy tasks](provisioner-cp.yaml) upload the key pair, SSH configuration
and example Git configuration to the guest. The example uses a fictional
Git identity. Set your own identity inside the guest before committing.

## Stop without deleting

Run `fbx stack stop -f dev-vm.yaml` to stop the listed running VMs while retaining
their disks, saved definitions, images and networks. Missing and already stopped
VMs are skipped. Restart with `fbx stack start -f dev-vm.yaml`; it creates missing
resources before starting the listed VMs. To start existing instances without
creating resources, use `fbx vm start -f dev-vm.yaml`.

## Cleanup

Run `./99_cleanup.sh` to delete `dev-one` and its disk, remove GitHub keys
titled `dev-sandbox` and delete local files matching `dev-sandbox*`.
If you skipped GitHub setup, use `fbx vm delete dev-one` to remove just the VM
and its disk. The registered network and image remain available for reuse.

To delete all networks, images and VMs listed in the YAML file, run
`fbx stack delete -f dev-vm.yaml`. Already absent resources are skipped; a network
referenced by another VM is retained with an error. This does not perform
GitHub or local key cleanup.
