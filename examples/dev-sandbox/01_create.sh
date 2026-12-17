#!/bin/bash
echo "Starting dev vm"
fbx vm start dev-one --ssh-pubkey "$(cat ~/.ssh/id_ed25519.pub)" --config dev-vm.yaml