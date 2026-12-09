#!/usr/bin/env bash

KEY_NAME="dev-sandbox"

# Find and remove the GitHub SSH key
gh api user/keys --jq ".[] | select(.title == \"$KEY_NAME\") | .id" |
while read -r key_id; do
    gh api --method DELETE "user/keys/$key_id"
done

echo "SSH key '$KEY_NAME' removed from GitHub."