#!/bin/sh
# SPDX-License-Identifier: EUPL-1.2
# Starts Alvenia with an administrator, then runs the tests with the CLI named by $CLI, terraform or tofu.
set -eu

export ALVENIA_KEYS_DIR=/tmp/keys ALVENIA_BLOB_ROOT=/tmp/blobs ALVENIA_LISTEN=127.0.0.1:8081
mkdir -p "$ALVENIA_KEYS_DIR" "$ALVENIA_BLOB_ROOT"
for key in kek-1 index-1; do
	head -c 32 /dev/urandom | base64 > "$ALVENIA_KEYS_DIR/$key"
done
chmod 0400 "$ALVENIA_KEYS_DIR"/*

export ALVENIA_URL="http://$ALVENIA_LISTEN" ALVENIA_USERNAME=admin
ALVENIA_PASSWORD="$(head -c 24 /dev/urandom | base64)"
export ALVENIA_PASSWORD
alvenia migrate --pre
echo "$ALVENIA_PASSWORD" | alvenia create-admin "$ALVENIA_USERNAME"
alvenia serve 2> /tmp/alvenia.log &
tries=0
until alvenia healthcheck 2> /dev/null; do
	tries=$((tries + 1))
	if [ "$tries" -ge 30 ]; then
		cat /tmp/alvenia.log
		exit 1
	fi
	sleep 1
done
alvenia migrate --post

TF_ACC_TERRAFORM_PATH="$(command -v "$CLI")"
export TF_ACC=1 TF_ACC_TERRAFORM_PATH
if [ "$CLI" = tofu ]; then
	export TF_ACC_PROVIDER_HOST=registry.opentofu.org
fi
"$CLI" version
# The sources belong to another user than the one of the container, which stops Git.
export GOFLAGS=-buildvcs=false
exec go test "$@"
