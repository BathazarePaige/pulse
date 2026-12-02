#!/bin/sh
# Saves the history of the subscription workflow that finished last, for the
# replay test. A sticky task queue is named after the computer its worker ran
# on, and that name has no business in the repository.
mkdir -p "$(dirname "$1")"
done='ExecutionStatus="Completed"'
id=$(temporal workflow list --query "$done" --limit 1 --output json | jq -r '.[0].execution.workflowId')
temporal workflow show --workflow-id "$id" --output json |
    jq '(.. | objects | select(.kind? == "TASK_QUEUE_KIND_STICKY") | .name) |= "sticky"' > "$1"
