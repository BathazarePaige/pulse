#!/bin/sh
# What each part of Pulse is busy with right now: the share of a CPU core that
# each service uses, and Postgres, in its container.
ps -o %cpu=,comm= -p "$(pgrep -d, -x gateway),$(pgrep -d, -x identity),$(pgrep -d, -x monitor)"
docker stats --no-stream --format '{{.CPUPerc}} postgres' pulse-postgres-1
