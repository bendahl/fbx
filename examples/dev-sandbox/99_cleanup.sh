#!/usr/bin/env bash

echo "Deleting VM"
fbx vm delete dev-one


echo "Removing ssh key from Github"
KEY_NAME="dev-sandbox"

# Find and remove the GitHub SSH key
gh api user/keys --jq ".[] | select(.title == \"$KEY_NAME\") | .id" |
while read -r key_id; do
    gh api --method DELETE "user/keys/$key_id"
done

echo "SSH key '$KEY_NAME' removed from GitHub."

rm dev-sandbox*
echo "Removed sandbox keypair from localhost"