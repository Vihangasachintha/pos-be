#!/bin/sh
set -eu

archive="/vault/wal/$1.cms"
[ -r "$archive" ] || exit 1
temporary="$2.m11"
trap 'rm -f "$temporary"' EXIT
openssl cms -decrypt -binary -inform DER -in "$archive" \
    -inkey /var/lib/postgresql/recovery.key -out "$temporary"
mv "$temporary" "$2"
