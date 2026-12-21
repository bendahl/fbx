#!/bin/bash
set -euo pipefail

echo "Creating and starting sandbox infrastructure"
fbx stack start -f dev-vm.yaml
