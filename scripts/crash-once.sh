#!/bin/sh
set -eu

if [ -f /tmp/crash-once ]; then
    exec /service "$@"
fi

/service "$@" &
child=$!
trap 'kill -TERM "$child"; wait "$child"' TERM INT

while [ ! -f /tmp/crash-now ]; do
    sleep 0.1
    if ! kill -0 "$child" 2>/dev/null; then
        wait "$child"
        exit 1
    fi
done

touch /tmp/crash-once
echo 'Crash fixture armed. Sending SIGKILL to the service process.'
kill -KILL "$child"
wait "$child"
