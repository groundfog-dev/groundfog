#!/usr/bin/env bash
# The session in the README's recording. `just demo` runs it in a terminal
# that util-linux script records (internal/devtool/demo.go), in a directory
# that holds only main.tf. It types each command, then runs it: everything
# shown below a prompt is what the command printed, and nothing is added.
#
# What the recording doesn't show: the Instance is Ephemeral and on free
# ports, so it runs beside the maintainer's own; groundfog's stderr, notes
# about the host it runs on, goes to $DEMO_STDERR, which `just demo` prints;
# and without a psql on PATH, psql runs from the image of the
# Cloud SQL instance's container.
set -euo pipefail

groundfog() { command groundfog "$@" 2>>"$DEMO_STDERR"; }

if ! command -v psql >/dev/null; then
  psql() {
    local image
    image=$(docker ps --filter name=-sql-demo-project-demo-db --format '{{.Image}}')
    docker run --rm --network host "$image" psql "$@"
  }
fi
export PSQL_PAGER=cat

prompt() { printf '\e[1;32m$\e[0m '; }

run() {
  local i
  sleep 0.8
  for ((i = 0; i < ${#1}; i++)); do
    printf '%s' "${1:i:1}"
    sleep 0.04
  done
  sleep 0.3
  printf '\n'
  eval "$1"
  prompt
}

prompt
run 'groundfog start --detach --services gcs,sql,gke'
run 'groundfog tofu-provider --project demo-project > provider_override.tf'
run 'tofu init'
run 'tofu apply -auto-approve'
run 'eval "$(groundfog env)"'
run 'kubectl get nodes'
run 'psql "postgresql://postgres:demo-password@$GROUNDFOG_SQL_DEMO_DB/shop" -c "show server_version"'
