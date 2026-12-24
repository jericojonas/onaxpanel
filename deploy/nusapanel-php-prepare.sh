#!/bin/sh
set -eu
umask 077
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH

if [ "$#" -ne 1 ]; then
  echo "Expected one site account" >&2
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
if [ -L "$marker" ] || [ ! -f "$marker" ] || [ "$(stat -c %u -- "$marker")" -ne 0 ]; then
  echo "Site is not registered by the administrator" >&2
  exit 1
fi
if [ -n "$(find "$marker" -maxdepth 0 -perm /022 -print -quit)" ]; then
  echo "Site registration is writable by other users" >&2
  exit 1
fi
if grep -Fxq 'static' "$marker"; then
  echo "PHP is not allowed for a static site registration" >&2
  exit 1
fi
for parent in /srv/nusapanel/sites /srv/nusapanel/sites/managed "/srv/nusapanel/sites/managed/$site"; do
  if [ -L "$parent" ] || [ ! -d "$parent" ] || [ "$(stat -c %u -- "$parent")" -ne 0 ] ||
     [ -n "$(find "$parent" -maxdepth 0 -perm /022 -print -quit)" ]; then
    echo "Site parent is not protected: $parent" >&2
    exit 1
  fi
done
public="/srv/nusapanel/sites/managed/$site/public"
if [ -L "$public" ] || [ ! -d "$public" ] || [ "$(stat -c %u -- "$public")" -ne "$uid" ]; then
  echo "Site public directory is not owned by its site account" >&2
  exit 1
fi
/usr/local/libexec/nusapanel-quota-check "$public" "$uid"

registry=/usr/local/share/nusapanel/site-databases
if [ -e "$registry" ] || [ -L "$registry" ]; then
  if [ -L "$registry" ] || [ ! -d "$registry" ] || [ "$(stat -c %u -- "$registry")" -ne 0 ] ||
     [ -n "$(find "$registry" -maxdepth 0 -perm /022 -print -quit)" ]; then
    echo "Database registration directory is not protected" >&2
    exit 1
  fi
  database_marker="$registry/$site"
  if [ -e "$database_marker" ] || [ -L "$database_marker" ]; then
    if [ -L "$database_marker" ] || [ ! -f "$database_marker" ] ||
       [ "$(stat -c %u -- "$database_marker")" -ne 0 ] ||
       [ -n "$(find "$database_marker" -maxdepth 0 -perm /022 -print -quit)" ] ||
       [ "$(stat -c %s -- "$database_marker")" -gt 50 ]; then
      echo "Database registration is not protected" >&2
      exit 1
    fi
    expected="n$(printf '%s' "$site" | od -An -tx1 | tr -d ' \n')"
    if [ "$(cat -- "$database_marker")" != "$expected" ] || [ ! -S /run/mysqld/mysqld.sock ]; then
      echo "Database registration or MariaDB socket is invalid" >&2
      exit 1
    fi
  fi
fi

base=/run/nusapanel-fpm
if [ -L "$base" ]; then
  echo "PHP socket parent must not be a symlink" >&2
  exit 1
fi
install -d -o root -g root -m 0711 "$base"
socket_dir="$base/$site"
if [ -L "$socket_dir" ]; then
  echo "PHP socket directory must not be a symlink" >&2
  exit 1
fi
install -d -o root -g root -m 0700 "$socket_dir"
setfacl -b -k "$socket_dir"
setfacl -m "u:$site:rwx,u:nusaweb:--x" "$socket_dir"
setfacl -d -m u:nusaweb:rw "$socket_dir"
rm -f -- "$socket_dir/fpm.sock"
