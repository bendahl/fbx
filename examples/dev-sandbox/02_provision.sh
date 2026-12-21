#!/bin/bash
echo "Setting up dev environment"
fbx stack provision -f dev-vm.yaml --ask-become-pass
