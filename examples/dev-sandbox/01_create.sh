#!/bin/bash
set -euo pipefail

echo "Creating sandbox infrastructure"
fbx stack create -f dev-vm.yaml
echo "Starting configured VMs"
fbx vm start -f dev-vm.yaml
