#!/usr/bin/env bash
# Self-test of the setup-groundfog action (groundfog-dev/setup-groundfog),
# run by .github/workflows/ci.yml (jobs "action" and "platforms") against
# this commit's binary: the exported environment reaches a running, seeded
# and configured instance. The action's repository has its own copy.
# EXPECT_SQL=0 skips Cloud SQL, for runners without Docker (macOS): psql
# reaches the instance over docker --network=host, which only Linux routes.
set -euo pipefail

fail() { echo "FAIL: $*" >&2; exit 1; }

sql=${EXPECT_SQL:-1}
vars="GROUNDFOG_GATEWAY GROUNDFOG_DATA_DIR GROUNDFOG_INSTANCE STORAGE_EMULATOR_HOST PUBSUB_EMULATOR_HOST"
[ "$sql" = 0 ] || vars="$vars GROUNDFOG_SQL_DB"
for v in $vars; do
  [ -n "${!v:-}" ] || fail "$v is not exported"
done
command -v groundfog >/dev/null || fail "groundfog is not on PATH"
[ "$(command -v groundfog)" = "$EXPECT_BIN" ] || fail "groundfog on PATH is $(command -v groundfog), want $EXPECT_BIN"

# The CLI finds the instance through GROUNDFOG_INSTANCE and GROUNDFOG_DATA_DIR.
groundfog status

# Seed: object, topic and subscription, SQL database.
got=$(curl -fsS "$STORAGE_EMULATOR_HOST/storage/v1/b/selftest-bucket/o/hello.txt?alt=media")
[ "$got" = "hello from the seed" ] || fail "seeded object: $got"
curl -fsS "http://$GROUNDFOG_GATEWAY/pubsub/v1/projects/selftest-proj/subscriptions/events-pull" | grep -q '"topic": *"projects/selftest-proj/topics/events"' ||
  fail "seeded subscription"
if [ "$sql" != 0 ]; then
  host=${GROUNDFOG_SQL_DB%:*} port=${GROUNDFOG_SQL_DB##*:}
  got=$(docker run --rm --network=host -e PGPASSWORD=selftest-app postgres:17.11-alpine \
    psql "host=$host port=$port user=app dbname=app" -tAc 'select current_user')
  [ "$got" = "app" ] || fail "psql as the seeded user: $got"
fi

# Config: strictProjects with only selftest-proj declared.
code=$(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' \
  -d '{"name":"undeclared-bucket"}' "$STORAGE_EMULATOR_HOST/storage/v1/b?project=undeclared-proj")
[ "$code" -ge 400 ] || fail "bucket in an undeclared project: HTTP $code (config not applied?)"

echo "setup-groundfog self-test passed"
