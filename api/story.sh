#!/bin/sh
# Asks every running subscription workflow where it is in its story.
running='WorkflowType="Lifecycle" AND ExecutionStatus="Running"'
show='.queryResult[0] | "tenant \(.Tenant[-6:])  \(.Status)  until \(.End[:16])  canceling \(.CancelAtEnd)"'
for id in $(temporal workflow list --query "$running" --output json | jq -r '.[].execution.workflowId'); do
    temporal workflow query --workflow-id "$id" --name story --output json | jq -r "$show"
done
