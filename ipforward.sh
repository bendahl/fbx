#!/bin/bash

sudo sysctl -w net.ipv4.ip_forward=1
# printf 'net.ipv4.ip_forward = 1\n' | sudo tee /etc/sysctl.d/90-fbx-forwarding.conf >/dev/null
