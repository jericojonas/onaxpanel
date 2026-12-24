#!/bin/sh
set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH

if [ "$(id -u)" -ne 0 ]; then
  echo "This Linux integration test must run as root" >&2
  exit 1
fi
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
work=$(mktemp -d /root/nusapanel-restore-integration.XXXXXXXX)
cleanup() {
  result=$?
  trap - EXIT
  rm -f -- "$work/nusapanel-restore-test.sh" "$work/nusapanel-restore-test-worker.sh" \
    "$work/valid.sql" "$work/invalid.sql" "$work/client-command.sql" "$work/empty.sql" || result=1
  rmdir "$work" || result=1
  exit "$result"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
umask 077
cp -- "$script_dir/nusapanel-restore-test.sh" "$script_dir/nusapanel-restore-test-worker.sh" "$work/"
printf 'CREATE DATABASE IF NOT EXISTS `restore_fixture`;\nUSE `restore_fixture`;\nCREATE TABLE example (id INT NOT NULL PRIMARY KEY);\nINSERT INTO example VALUES (1);\n' > "$work/valid.sql"
printf 'USE `restore_fixture`;\nNOT VALID SQL;\n' > "$work/invalid.sql"
printf 'USE `restore_fixture`;\n\\! /usr/bin/touch /tmp/should-not-exist\nCREATE TABLE t (i INT);\n' > "$work/client-command.sql"
: > "$work/empty.sql"

expect_failure() {
  if output=$(sh "$work/nusapanel-restore-test.sh" "$1" "$2" 2>&1); then
    echo "Restore test unexpectedly accepted $3" >&2
    exit 1
  fi
  if [ "$4" = journal ]; then
    unit=$(printf '%s\n' "$output" | sed -n 's/^Running as unit: \([^; ]*\).*/\1/p')
    if [ -z "$unit" ] || ! journalctl -u "$unit" --no-pager -o cat | grep -Fq "$5"; then
      echo "Restore test failed for an unexpected reason: $3" >&2
      exit 1
    fi
  elif ! printf '%s\n' "$output" | grep -Fq "$5"; then
    echo "Restore test failed for an unexpected reason: $3" >&2
    exit 1
  fi
}

sh "$work/nusapanel-restore-test.sh" "$work/valid.sql" restore_fixture
expect_failure "$work/invalid.sql" restore_fixture "invalid SQL" journal "Database dump import failed"
expect_failure "$work/client-command.sql" restore_fixture "a client shell command" journal "Database dump import failed"
expect_failure "$work/empty.sql" restore_fixture "a database with no tables" journal "Restored database contains no base tables"
expect_failure "$work/valid.sql" 'bad;name' "an invalid database name" output "Invalid database name"
chmod 0644 "$work/valid.sql"
expect_failure "$work/valid.sql" restore_fixture "a world-readable dump" output "Dump must be a root-owned regular file"
chmod 0600 "$work/valid.sql"
chmod 0770 "$work"
expect_failure "$work/valid.sql" restore_fixture "a group-writable parent directory" output "Restore test paths must have root-owned"
chmod 0700 "$work"
echo "Isolated database restore integration tests passed"
