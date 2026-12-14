#!/usr/bin/env bash
set -euo pipefail

if ! server_version=$(docker version --format '{{.Server.Version}}'); then
  echo 'Cannot read the Docker Engine version. Start your local Docker daemon and check access.' >&2
  exit 1
fi

# Older engines do not guarantee localhost port isolation on a shared network.
if [[ ! "$server_version" =~ ^([1-9][0-9]{0,2})\.[0-9]+\.[0-9]+($|[+.-]) ]] || ((BASH_REMATCH[1] < 28)); then
  printf 'Keyless practice requires Docker Engine 28.0.0 or later (found %s).\n' "${server_version:-unknown}" >&2
  exit 1
fi
