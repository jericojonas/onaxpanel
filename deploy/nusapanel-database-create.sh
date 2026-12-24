#!/bin/sh
set -eu
umask 077
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH

if [ "$(id -u)" -ne 0 ] || [ "$#" -ne 1 ]; then
  echo "Expected root and one registered site account" >&2
  exit 1
fi
site=$1
case "$site" in
  nusa-s-[a-z0-9]*) ;;
  *) echo "Invalid site account" >&2; exit 1 ;;
esac
case "$site" in
  *[!a-z0-9-]*|*--*|*-) echo "Invalid site account" >&2; exit 1 ;;
esac
if [ "${#site}" -gt 24 ]; then
  echo "Site account is too long" >&2
  exit 1
fi
uid=$(id -u -- "$site")
if [ "$uid" -eq 0 ]; then
  echo "Root cannot be a site account" >&2
  exit 1
fi
uid_count=$(getent passwd | awk -F: -v uid="$uid" '$3 == uid { count++ } END { print count+0 }')
if [ "$uid_count" -ne 1 ]; then
  echo "Site UID must be unique" >&2
  exit 1
fi

for parent in /usr/local/share /usr/local/share/nusapanel /usr/local/share/nusapanel/sites; do
  if [ -L "$parent" ] || [ ! -d "$parent" ] || [ "$(stat -c %u -- "$parent")" -ne 0 ] ||
     [ -n "$(find "$parent" -maxdepth 0 -perm /022 -print -quit)" ]; then
    echo "Site registration parent is not protected: $parent" >&2
    exit 1
  fi
done
marker="/usr/local/share/nusapanel/sites/$site"
if [ -L "$marker" ] || [ ! -f "$marker" ] || [ "$(stat -c %u -- "$marker")" -ne 0 ] ||
   [ -n "$(find "$marker" -maxdepth 0 -perm /022 -print -quit)" ]; then
  echo "Site is not registered by the administrator" >&2
  exit 1
fi

lockdir=/run/nusapanel-database
if [ -L "$lockdir" ]; then
  echo "Database lock directory must not be a symlink" >&2
  exit 1
fi
if [ -e "$lockdir" ] && { [ ! -d "$lockdir" ] || [ "$(stat -c %u -- "$lockdir")" -ne 0 ] ||
   [ -n "$(find "$lockdir" -maxdepth 0 -perm /077 -print -quit)" ]; }; then
  echo "Database lock directory is not protected" >&2
  exit 1
fi
install -d -o root -g root -m 0700 "$lockdir"
if [ -L "$lockdir/create.lock" ] || { [ -e "$lockdir/create.lock" ] &&
   { [ ! -f "$lockdir/create.lock" ] || [ "$(stat -c %u -- "$lockdir/create.lock")" -ne 0 ]; }; }; then
  echo "Database lock file is not protected" >&2
  exit 1
fi
exec 9>"$lockdir/create.lock"
if ! flock -w 30 9; then
  echo "Another database provisioning operation is in progress" >&2
  exit 1
fi

database="n$(printf '%s' "$site" | od -An -tx1 | tr -d ' \n')"
sql() {
  /usr/bin/mariadb --no-defaults --protocol=socket --user=root --batch --skip-column-names --execute "$1"
}
database_count=$(sql "SELECT COUNT(*) FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = '$database'")
user_count=$(sql "SELECT COUNT(*) FROM mysql.user WHERE User = '$site'")
grant_count=$(sql "SELECT
  (SELECT COUNT(*) FROM mysql.db WHERE User = '$site') +
  (SELECT COUNT(*) FROM mysql.tables_priv WHERE User = '$site') +
  (SELECT COUNT(*) FROM mysql.columns_priv WHERE User = '$site') +
  (SELECT COUNT(*) FROM mysql.procs_priv WHERE User = '$site') +
  (SELECT COUNT(*) FROM mysql.proxies_priv WHERE User = '$site' OR Proxied_user = '$site') +
  (SELECT COUNT(*) FROM mysql.roles_mapping WHERE User = '$site')")
if [ "$database_count" != 0 ] || [ "$user_count" != 0 ] || [ "$grant_count" != 0 ]; then
  echo "Database, database user, or existing grants conflict; no changes made" >&2
  exit 1
fi

registry=/usr/local/share/nusapanel/site-databases
if [ -L "$registry" ] || { [ -e "$registry" ] &&
   { [ ! -d "$registry" ] || [ "$(stat -c %u -- "$registry")" -ne 0 ] ||
     [ -n "$(find "$registry" -maxdepth 0 -perm /022 -print -quit)" ]; }; }; then
  echo "Database registration directory is not protected" >&2
  exit 1
fi
install -d -o root -g root -m 0755 "$registry"
if [ -e "$registry/$site" ] || [ -L "$registry/$site" ]; then
  echo "Database registration already exists; no changes made" >&2
  exit 1
fi

if ! sql "CREATE DATABASE \`$database\` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci"; then
  echo "Database creation failed; inspect MariaDB state before retrying" >&2
  exit 1
fi
if ! sql "CREATE USER '$site'@'localhost' IDENTIFIED VIA unix_socket WITH MAX_USER_CONNECTIONS 8"; then
  echo "Database user creation failed after database creation; inspect MariaDB state before retrying" >&2
  exit 1
fi
if ! sql "SET SESSION sql_mode=CONCAT_WS(',', @@sql_mode, 'NO_AUTO_CREATE_USER');
  GRANT SELECT, INSERT, UPDATE, DELETE, CREATE, ALTER, DROP, INDEX, CREATE TEMPORARY TABLES, LOCK TABLES, CREATE VIEW, SHOW VIEW, CREATE ROUTINE, ALTER ROUTINE, EXECUTE, TRIGGER ON \`$database\`.* TO '$site'@'localhost'"; then
  echo "Database grant failed after creation; inspect MariaDB state before retrying" >&2
  exit 1
fi
if ! temp=$(mktemp "$registry/.database-XXXXXXXX"); then
  echo "Database registration could not be staged after creation; inspect MariaDB state before retrying" >&2
  exit 1
fi
trap 'rm -f -- "$temp"' EXIT
trap 'exit 1' HUP INT TERM
if ! printf '%s\n' "$database" > "$temp" || ! chmod 0644 "$temp"; then
  echo "Database registration could not be written after creation; inspect MariaDB state before retrying" >&2
  exit 1
fi
if ! ln -- "$temp" "$registry/$site"; then
  echo "Database registration failed after creation; inspect MariaDB state before retrying" >&2
  exit 1
fi
rm -f -- "$temp"
trap - EXIT HUP INT TERM
printf 'Created local database %s for site account %s\n' "$database" "$site"
