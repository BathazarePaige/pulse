#!/bin/sh
# Runs a command, and says how much memory the program $1 held while it ran:
# its resident size at its highest, looked at ten times a second.
name=$1
shift
pid=$(pgrep -x "$name" | head -1)
"$@" &
job=$!
most=0
while kill -0 $job 2>/dev/null; do
    rss=$(ps -o rss= -p "$pid" | tr -d ' ')
    [ "${rss:-0}" -gt "$most" ] && most=$rss
    sleep 0.1
done
wait $job
echo "$name held $((most / 1024)) MB at most"
