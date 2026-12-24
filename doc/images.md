# Images

[Documentation index](README.md)

An image is a reusable `name:tag` template containing an ext4 root filesystem,
kernel and initramfs. Each VM receives an independent writable copy. Image
preparation runs as your regular user after [installation](install.md).

## Compatible images

Use an uncompressed raw ext4 filesystem or a raw GPT/MBR disk with an ext4 root
partition, using 512-byte sectors. Downloads must use HTTPS. Compressed archives,
QCOW2 files and filesystem formats other than ext4 are not accepted directly.
The image must match your host architecture and provide:

- A compatible kernel and initramfs in `/boot`.
- cloud-init with the NoCloud datasource.
- OpenSSH server and sudo.

FBX extracts the root filesystem and boot files without mounting the image as
root. For partitioned disks it adapts the root filesystem's fstab for VM use.

## Create and list templates

```bash
# Debian/Ubuntu reports amd64 or arm64 for the supported host architectures.
arch=$(dpkg --print-architecture)

# Download and prepare the current Debian 13 cloud image.
fbx image create \
  "https://cloud.debian.org/images/cloud/trixie/latest/debian-13-genericcloud-${arch}.raw" \
  debian:13

# List registered image names and their extracted kernel paths.
fbx image list
```

Prefer a versioned raw image URL with a published digest for repeatable builds.
After setting `RAW_IMAGE_URL` to that URL and `RAW_IMAGE_DIGEST` to its digest:

```bash
# The digest includes its algorithm, for example sha512: followed by hex digits.
fbx image create "$RAW_IMAGE_URL" debian:13-pinned --digest "$RAW_IMAGE_DIGEST"
```

`--digest` accepts `sha256:`, `sha512:` and `md5:` prefixes with the matching
hexadecimal digest length; prefer the provider's SHA-256 or SHA-512 digest.
FBX verifies downloaded and cached content when a digest is configured. Without
one, HTTPS protects transport but FBX does not pin the image content.

Image names and tags start with a lowercase letter or digit and are each at
most 48 characters. Both accept lowercase letters, digits, underscores and
hyphens; tags additionally accept dots. A tag is a local template label and is
not automatically updated when the source image changes.

Repeating creation with exactly the same URL and digest reuses a registered
template. A different URL or digest under the same name is rejected. Use a new
tag for a new build, or delete and recreate the template. An existing tag is not
refreshed just because its `latest` source URL serves different content.

## Use an image

```bash
# Prepare a VM from the registered template, retaining the template for reuse.
fbx vm create dev-one --image debian:13 --disk 8 \
  --ssh-pubkey "$(cat ~/.ssh/id_ed25519.pub)"
fbx vm start dev-one
```

`--disk` sets the VM's writable root capacity in decimal GB. Omit it or use 0
to keep the template's root filesystem size. The base template is unaffected by
VM writes. See [VM settings](vm.md#creation-settings) for the other flags.

## YAML configuration

Save as `images.yaml`. This example is for amd64; change the filename to
`debian-13-genericcloud-arm64.raw` for an arm64 host.

```yaml
# Images can be prepared from a stack file without defining any VMs.
image:
  debian:13:
    url: https://cloud.debian.org/images/cloud/trixie/latest/debian-13-genericcloud-amd64.raw
    # For repeatable imports, pin a versioned URL and add its published digest:
    # digest: sha512:<published-hex-digest>
```

```bash
# Prepare all listed templates; this file has no VM startup phase.
fbx stack create -f images.yaml

# Delete just the listed templates.
fbx stack delete -f images.yaml
```

See [stacks](stack.md) to create images, networks and VMs together.

## Delete templates and understand caching

```bash
# Remove one template; existing VMs retain their own disks and boot files.
fbx image delete debian:13

# Delete all your templates after a confirmation prompt (defaults to no).
fbx image delete --all
```

Templates live under `~/.local/share/fcimages/images/<name>:<tag>/`. Raw downloads
are cached separately under `/var/tmp/fcrawimg/<uid>/`, keyed by URL and digest.
Deleting a template or stack leaves the raw cache intact. Recreating the same
template can therefore reuse its cached download; it does not force a new fetch.
The CLI has no cache-pruning command. A new VM requires its template, while an
already prepared VM can restart after template deletion.
