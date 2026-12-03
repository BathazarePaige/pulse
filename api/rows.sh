#!/bin/sh
# Copies the checks of the organization $1 the first way, with a workflow
# whose step hands back every row, and says how big its history got.
id=export/rows/$1
temporal workflow start --type Export --task-queue lifecycle --workflow-id $id --input "\"$1\"" >/dev/null
for i in $(seq 120); do
    status=$(temporal workflow describe -w $id -o json | jq -r .workflowExecutionInfo.status)
    [ "$status" != WORKFLOW_EXECUTION_STATUS_RUNNING ] && break
    failure=$(temporal workflow describe -w $id -o json |
        jq -r '.pendingActivities[0].lastFailure.message // empty')
    [ -n "$failure" ] && break
    sleep 0.5
done
temporal workflow describe -w $id -o json | jq -c '{status: .workflowExecutionInfo.status,
    history: "\(.workflowExecutionInfo.historySizeBytes | tonumber / 1000 | floor) KB",
    refused: .pendingActivities[0].lastFailure.message}'
# A refused step would be tried for ever: this one is stopped here.
[ -n "$failure" ] && temporal workflow terminate -w $id --reason "too big" >/dev/null
true
