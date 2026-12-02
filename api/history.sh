#!/bin/sh
# Saves a subscription workflow's history for the replay test: the one that
# finished last, or the newest one in the state $2 names, like Running. A
# sticky task queue is named after the computer its worker ran on, and that
# name has no business in the repository.
mkdir -p "$(dirname "$1")"
done="ExecutionStatus=\"${2:-Completed}\""
id=$(temporal workflow list --query "$done" --limit 1 --output json | jq -r '.[0].execution.workflowId')
temporal workflow show --workflow-id "$id" --output json |
    jq '(.. | objects | select(.kind? == "TASK_QUEUE_KIND_STICKY") | .name) |= "sticky"' > "$1"
