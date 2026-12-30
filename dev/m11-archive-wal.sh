#!/bin/sh
set -eu

# Each rehearsal gets a new archive directory and a single source cluster.
source=$1
target="/vault/wal/$2.cms"
if [ -s "$target" ]; then
    sync -f /vault/wal
    exit 0
fi
temporary=$(mktemp "/vault/wal/$2.XXXXXXXX")
trap 'rm -f "$temporary"' EXIT
openssl cms -encrypt -binary -stream -outform DER -aes-256-gcm \
    -recip /media-key/recovery.crt -in "$source" -out "$temporary"
# PostgreSQL may recycle a WAL file after success. Flush the file and rename
# before acknowledging the archive, including on a retry.
sync "$temporary"
mv "$temporary" "$target"
sync -f /vault/wal
