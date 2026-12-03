#!/bin/sh
set -eu

old_count=0
new_count=0
post_count=0
attempts=0
failures=0
started=$(date +%s)

# Four requests per second at most, below even a single replica's default limit.
while [ "$(($(date +%s) - started))" -lt 160 ]; do
    phase=rolling
    if [ -f /tmp/rollout-complete ]; then
        phase=complete
        post_count=$((post_count + 1))
    fi

    attempts=$((attempts + 1))
    url=http://reliable-service:8080/api/v1/hello
    if response=$(curl --noproxy '*' --silent --show-error --max-time 2 --write-out '\n%{http_code}' "$url"); then
        status=$(printf '%s\n' "$response" | tail -n 1)
        if [ "$status" = 200 ] && printf '%s\n' "$response" | grep -qE '"version"[[:space:]]*:[[:space:]]*"v2"'; then
            new_count=$((new_count + 1))
        elif [ "$status" = 200 ] && [ "$phase" = rolling ] &&
            printf '%s\n' "$response" | grep -qE '"version"[[:space:]]*:[[:space:]]*"v1"'; then
            old_count=$((old_count + 1))
            if [ "$old_count" -eq 1 ]; then
                echo 'Observed version v1 through the ClusterIP Service.'
            fi
        else
            failures=$((failures + 1))
            printf 'Request %s failed in phase %s: %s\n' "$attempts" "$phase" "$response"
        fi
    else
        failures=$((failures + 1))
        printf 'Request %s failed in phase %s: curl transport error\n' "$attempts" "$phase"
    fi

    [ "$post_count" -lt 4 ] || break
    sleep 0.25
done

printf 'Rollout traffic: %d requests, %d failures, %ds elapsed, v1=%d, v2=%d, post-rollout=%d.\n' \
    "$attempts" "$failures" "$(($(date +%s) - started))" "$old_count" "$new_count" "$post_count"
[ "$failures" -eq 0 ] && [ "$old_count" -gt 0 ] && [ "$new_count" -ge 4 ] && [ "$post_count" -eq 4 ]
