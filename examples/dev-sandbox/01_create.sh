#!/bin/bash
set -euo pipefail

echo "Creating sandbox infrastructure"
fbx apply -f dev-vm.yaml
echo "Starting dev VM"
fbx vm start dev-one
