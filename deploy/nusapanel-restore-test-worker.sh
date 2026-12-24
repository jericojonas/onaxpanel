#!/bin/sh
set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH

runtime="/run/$1"
database=$2
data="$runtime/data"
socket="$runtime/mariadb.sock"
pid=
cleanup() {
  result=$?
  trap - EXIT
  if [ -n "$pid" ]; then
    if kill -0 "$pid" 2>/dev/null && ! kill "$pid"; then
      echo "Could not stop the isolated MariaDB instance" >&2
      result=1
    fi
    if wait "$pid"; then
      :
    else
      status=$?
      if [ "$result" -eq 0 ] && [ "$status" -ne 143 ]; then
        echo "The isolated MariaDB instance exited unexpectedly" >&2
        result=1
      fi
    fi
  fi
  exit "$result"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

mkdir "$data"
if ! mariadb-install-db --no-defaults --datadir="$data" \
  --auth-root-authentication-method=normal --skip-test-db \
  --innodb-buffer-pool-size=32M --innodb-log-file-size=16M >"$runtime/install.log" 2>&1; then
  echo "Could not initialize the isolated MariaDB instance" >&2
  exit 1
fi
mariadbd --no-defaults --datadir="$data" --socket="$socket" --pid-file="$runtime/mariadb.pid" \
  --skip-networking --skip-log-bin --event-scheduler=OFF --performance-schema=OFF \
  --innodb-buffer-pool-size=32M --innodb-log-file-size=16M --max-connections=10 \
  --log-error="$runtime/server.log" &
pid=$!
ready=0
for attempt in $(seq 1 60); do
  if mariadb-admin --no-defaults --protocol=socket --socket="$socket" --user=root ping >/dev/null 2>&1; then
    ready=1
    break
  fi
  if ! kill -0 "$pid" 2>/dev/null; then
    echo "The isolated MariaDB instance stopped during startup" >&2
    exit 1
  fi
  sleep 1
done
if [ "$ready" -ne 1 ]; then
  echo "Timed out waiting for isolated MariaDB" >&2
  exit 1
fi
if ! mariadb --no-defaults --protocol=socket --socket="$socket" --user=root \
  --execute "CREATE DATABASE \`$database\`" >"$runtime/create.log" 2>&1; then
  echo "Could not create the isolated test database" >&2
  exit 1
fi
if ! mariadb --no-defaults --protocol=socket --socket="$socket" --user=root \
  --binary-mode --one-database "$database" >"$runtime/import.log" 2>&1; then
  echo "Database dump import failed; check dump integrity and MariaDB compatibility" >&2
  exit 1
fi
if ! count=$(mariadb --no-defaults --protocol=socket --socket="$socket" --user=root \
  --batch --skip-column-names --execute \
  "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = '$database' AND table_type = 'BASE TABLE'"); then
  echo "Could not inspect the restored database" >&2
  exit 1
fi
case "$count" in
  ''|*[!0-9]*|0) echo "Restored database contains no base tables" >&2; exit 1 ;;
esac
echo "Restored database contains $count base table(s)"
