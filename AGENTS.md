# FBX - Firecracker Sandbox
FBX is a Linux cli tool written in Go that orchestrates local firecacker micro vm instances on a Linux KVM host.
VM configuration is done declaratively, using yaml. 
Configuration options can be overridden using command line flags.
Raw disk images provide the gues operating system.
Kernel image, initrd and root filesystem are built from these raw files.
Images can be downloaded from the internet, using HTTPS.
Image versions can be pinned by hashes.
Each image gets a name and version, much like Docker images (e.g. debian:13).
Networks are named and can be created, listed as well as deleted.
Multiple VMs can be attached to the same network.

Keep installer and manager responsibilities separate from the calling user's image preparation and provisioning. 
Authenticate management clients using Unix peer credentials. Never feed user-supplied executable files into the jailer as host programs. 
All host VM launches must go through the jailer and use the Firecracker Unix API. 
Preserve the separation between a named shared subnet and individual VM TAP interfaces.

## Development Stack:
All development is done in Go.
Examples may also contains Bash scripts.

Rules to follow:
- Security is a primary concnern. Always consider possible security risks and attack vectors introduced by a change.
- Use the Go standard library where possible.
- Stick to the Go standard library for command line parsing and follow the same parsing logic as used in github.com/bendahl/tnt and github.com/bendahl/represent.
- Use as little external dependencies as possible.
- Prefer `golang.org/x` packages over other external dependencies when including external dependencies.
- yaml handling is done by yaml/v4
- Testing is done using the go testing functionality only, use no external dependencies.
- Create tests for new functionality. Consider possible edge cases in your code.
- Make sure that tests can be run independently of hardware or virtualization where possible.
- Run go test ./... and go vet ./... for each change.
- Generally ensure that used packages are mained and widely used.
- Prefer packages with fewer dependencies.
- Follow Effective Go and the Go Proverbs.
- Keep functions short and focused (single responsibility principle).
- Minimize dependencies on external tools that need to be present on the host.


## Repository Structure
Adhere to these rules regarding placement of functionality and package structure:

- main.go is the main entry point of the application. Command routing is also done here.
- flag parsing is done in the cmd/ package
- reusable code is located under pkg/
- each logical module, such as image handling, provisioning, etc. should get its own directory and package underneath pkg/
- ssh handling is solely done in one place: the ssh client, located under pkg/sshclient
- the managment logic (control plane) is located under pkg/manager/
- image handling is done in pkg/images

