#!/usr/bin/env bash

echo "Adding ssh key to Github"
KEY_NAME="dev-sandbox"

# Remove existing local keys
rm -f "$KEY_NAME" "$KEY_NAME.pub"

# Generate a new SSH key pair without a passphrase
ssh-keygen -t ed25519 -C "$KEY_NAME" -f "$KEY_NAME" -N ""

# Authenticate with GitHub via web browser
gh auth login --web --scopes admin:public_key

# Remove any existing GitHub key with the same title
gh api user/keys --jq ".[] | select(.title == \"$KEY_NAME\") | .id" |
while read -r key_id; do
    gh api --method DELETE "user/keys/$key_id"
done

# Add the new public key to GitHub
gh ssh-key add "$KEY_NAME.pub" --title "$KEY_NAME"

echo "SSH key '$KEY_NAME' successfully created and added to GitHub."

fbx vm provision dev-one ./provisioner-cp.yaml