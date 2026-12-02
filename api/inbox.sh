#!/bin/sh
# Who has mail in Mailpit, and what it's about. The newest message comes first.
curl -s localhost:8025/api/v1/messages | jq -r '.messages[] | "\(.To[0].Address)  \(.Subject)"'
