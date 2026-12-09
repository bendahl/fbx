#!/usr/bin/env bash
set -Eeuo pipefail

fetch() {
    curl -fsSL --retry 3 --proto '=https' --proto-redir '=https' "$1"
}

verify_sha256() {
    [[ $1 =~ ^[[:xdigit:]]{64}$ ]] || { echo "Missing or invalid SHA-256 for $2" >&2; exit 1; }
    printf '%s  %s\n' "$1" "$2" | sha256sum --check --status
}

case "$(uname -m)" in
    x86_64) arch=amd64; lazy_arch=x86_64; codex_arch=x86_64 ;;
    aarch64) arch=arm64; lazy_arch=arm64; codex_arch=aarch64 ;;
    *) echo "Unsupported guest architecture" >&2; exit 1 ;;
esac
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

if [[ ${1:-} != --user ]]; then
    [[ $EUID == 0 && -n ${SUDO_USER:-} && $SUDO_USER != root ]] || {
        echo 'Run this script as a provisioner with become: true.' >&2
        exit 1
    }
    apt-get update
    DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
        build-essential git jq vim tmux curl ca-certificates bash-completion bubblewrap xz-utils
    release=$(fetch 'https://go.dev/dl/?mode=json' | jq -cer --arg arch "$arch" \
        'first(.[] | select(.stable) | .files[] | select(.os=="linux" and .arch==$arch and .kind=="archive"))')
    archive=$(jq -er '.filename' <<<"$release")
    [[ $archive =~ ^go[0-9.]+\.linux-(amd64|arm64)\.tar\.gz$ ]]
    fetch "https://go.dev/dl/$archive" >"$work/go.tar.gz"
    verify_sha256 "$(jq -er '.sha256' <<<"$release")" "$work/go.tar.gz"
    rm -rf -- /usr/local/go
    tar -C /usr/local -xzf "$work/go.tar.gz"
    /usr/local/go/bin/go version
    runuser -u "$SUDO_USER" -- bash "$0" --user
    exit
fi
[[ $EUID != 0 ]]

bin="$HOME/.local/bin"
completions="$HOME/.local/share/bash-completion/completions"
install -d "$bin" "$completions"
export PATH="$bin:/usr/local/go/bin:$PATH"

# Use the release asset's published SHA-256, and fail if it is unavailable.
github_asset() {
    local repo=$1 pattern=$2 dest=$3 release asset url digest
    release=$(fetch "https://api.github.com/repos/$repo/releases/latest")
    asset=$(jq -cer --arg pattern "$pattern" \
        '[.assets[] | select(.name | test($pattern))] | if length==1 then .[0] else error("expected one matching release asset") end' <<<"$release")
    url=$(jq -er '.browser_download_url' <<<"$asset")
    digest=$(jq -er '.digest | select(startswith("sha256:")) | ltrimstr("sha256:")' <<<"$asset")
    [[ $url == "https://github.com/$repo/releases/download/"* ]]
    fetch "$url" >"$dest"
    verify_sha256 "$digest" "$dest"
}

github_asset openai/codex "^codex-${codex_arch}-unknown-linux-musl\\.tar\\.gz$" "$work/codex.tar.gz"
tar -xOzf "$work/codex.tar.gz" "codex-${codex_arch}-unknown-linux-musl" >"$work/codex"
install -m 0755 "$work/codex" "$bin/codex"

github_asset mikefarah/yq "^yq_linux_${arch}$" "$work/yq"
install -m 0755 "$work/yq" "$bin/yq"

github_asset jesseduffield/lazygit "^lazygit_[0-9.]+_linux_(${lazy_arch}|${arch})\\.tar\\.gz$" "$work/lazygit.tar.gz"
tar -xOzf "$work/lazygit.tar.gz" lazygit >"$work/lazygit"
install -m 0755 "$work/lazygit" "$bin/lazygit"

version=$(fetch https://dl.k8s.io/release/stable.txt)
[[ $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
url="https://dl.k8s.io/release/$version/bin/linux/$arch/kubectl"
fetch "$url" >"$work/kubectl"
verify_sha256 "$(fetch "$url.sha256")" "$work/kubectl"
install -m 0755 "$work/kubectl" "$bin/kubectl"

version=$(fetch https://api.github.com/repos/helm/helm/releases/latest | jq -er '.tag_name')
[[ $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
url="https://get.helm.sh/helm-$version-linux-$arch.tar.gz"
fetch "$url" >"$work/helm.tar.gz"
read -r digest _ <<<"$(fetch "$url.sha256sum")"
verify_sha256 "$digest" "$work/helm.tar.gz"
tar -xOzf "$work/helm.tar.gz" "linux-$arch/helm" >"$work/helm"
install -m 0755 "$work/helm" "$bin/helm"

github_asset derailed/k9s "^k9s_Linux_${arch}\\.tar\\.gz$" "$work/k9s.tar.gz"
tar -xOzf "$work/k9s.tar.gz" k9s >"$work/k9s"
install -m 0755 "$work/k9s" "$bin/k9s"

"$bin/yq" shell-completion bash >"$completions/yq"
"$bin/kubectl" completion bash >"$completions/kubectl"
"$bin/helm" completion bash >"$completions/helm"
"$bin/k9s" completion bash >"$completions/k9s"
# Lazygit uses flags rather than a completion subcommand.
flags=$("$bin/lazygit" --help | awk '$1 ~ /^--?[[:alnum:]-]+,?$/ { gsub(/,/, "", $1); print $1; if ($2 ~ /^--[[:alnum:]-]+$/) print $2 }' | sort -u | paste -sd ' ' -)
printf 'complete -W %q lazygit\n' "$flags" >"$completions/lazygit"

git clone --depth 1 https://github.com/bendahl/dotfiles.git "$work/dotfiles"
install -m 0644 "$work/dotfiles/.vimrc" "$HOME/.vimrc"
install -m 0644 "$work/dotfiles/.tmux.conf" "$HOME/.tmux.conf"

path_setting='export PATH="$HOME/.local/bin:/usr/local/go/bin:$PATH"'
for rc in "$HOME/.profile" "$HOME/.bashrc"; do
    touch "$rc"
    if ! grep -Fxq "$path_setting" "$rc"; then
        printf '\n%s\n' "$path_setting" >>"$rc"
    fi
done
