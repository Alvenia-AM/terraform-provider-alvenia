#!/bin/sh
# SPDX-License-Identifier: EUPL-1.2
# Runs the acceptance tests against a throwaway Alvenia: test/acceptance/run.sh [terraform|tofu] [go test arguments].
set -eu

cd "$(dirname "$0")"
CLI="${1:-terraform}"
case "$CLI" in
	terraform | tofu) ;;
	*)
		echo "usage: $0 [terraform|tofu] [go test arguments]" >&2
		exit 64
		;;
esac
[ "$#" -eq 0 ] || shift
[ "$#" -gt 0 ] || set -- ./...
export CLI
# One project per CLI, so that both can run at once.
project="alvenia-provider-acceptance-$CLI"
# dash runs no EXIT trap when a signal ends it.
trap 'exit 130' INT TERM
trap 'docker compose -p "$project" down --timeout 1 > /dev/null 2>&1' EXIT
docker compose -p "$project" run --build --rm --quiet-pull tests "$@"
