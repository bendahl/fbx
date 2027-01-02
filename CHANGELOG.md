# Changelog

Notable user-facing changes to FBX are recorded here.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.0.0/).
Versions use the `MAJOR.MINOR.PATCH` form of
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).
FBX is experimental (`0.x`); minor releases may include breaking changes.

## [Unreleased]

### Added

- VM name completion: `fbx vm start` suggests stopped VMs, `fbx vm stop`
  suggests running VMs, and `fbx vm delete` suggests all registered VMs.
- Name completion for `fbx network delete` and `fbx image delete`.
  Image completion works without the manager.

## [0.3.0] - 2026-12-28

### Security

- Generate and install a unique SSH host key when creating each VM, and
  register its public identity in `known_hosts` before first boot.
  Provisioning commands and file transfers now strictly verify guest identity.
  VM deletion removes matching managed trust while preserving unrelated entries.

### Changed

- **Breaking:** Starting or provisioning existing VMs now requires matching
  public `host.json` metadata. For VMs created before this release, restore
  metadata from a trusted source or recreate the VM after backing up its data.

### Fixed

- Make interrupted VM deletion retryable, including file and SSH-trust cleanup
  after the manager has already removed the VM registration.
- Report SSH authentication and host-key failures immediately during
  provisioning, before requesting the guest sudo password.

## [0.2.0] - 2026-12-21

### Added

- `fbx vm create` to prepare a stopped VM without booting it.
- `fbx stack create`, `start`, `stop`, and `delete` to manage environments
  defined in YAML files. Resources omitted from the file are retained.
- `--file` (`-f`) selection for `fbx vm start` and `fbx vm stop`.
- Ordered provisioning taskfile lists in VM configuration, applied through
  `fbx stack provision -f FILE` or `fbx stack start -f FILE --provision`.
- Standalone Linux amd64 and arm64 binaries with SHA-256 checksums,
  available through GitHub Releases.

### Changed

- **Breaking:** `fbx vm start` now starts existing VMs using their saved
  settings. Its `--all` option selects all registered VMs.
- **Breaking:** Rename the provisioning taskfile's top-level key from
  `provisioner` to `tasks`. Existing taskfiles must be updated.

### Removed

- `fbx vm start --config` and creation flags such as `--image` and
  `--ssh-pubkey`. Use `fbx vm create` for single-VM creation or
  `fbx stack start -f FILE` for YAML-based creation and startup.

## [0.1.0] - 2026-12-20

### Added

- Initial experimental support for local Firecracker VMs on Linux amd64
  and arm64 hosts, configured through CLI flags or YAML.
- Independent writable VM disks, saved settings, and IP reservations
  retained across stops and host reboots.
- Shared private IPv4 networks with automatic address allocation and
  outbound NAT.
- Reusable image templates with raw-image import, download caching,
  and optional digest verification.
- Cloud-init guest setup and SSH provisioning with Bash commands, scripts,
  recursive uploads and downloads, sudo, and offline task previews.
- Firecracker and jailer installation and upgrades with checksum
  verification, plus systemd service management.
- CLI and manager version reporting, manager upgrades with separate
  replacement and restart confirmations, command help, and shell completion.

[Unreleased]: https://github.com/bendahl/fbx/compare/v0.3.0...HEAD
[0.3.0]: https://github.com/bendahl/fbx/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/bendahl/fbx/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/bendahl/fbx/tree/v0.1.0
