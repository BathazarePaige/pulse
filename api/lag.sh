#!/bin/sh
# How far behind the meter is: the usage events in NATS that metering hasn't
# stored yet.
nats consumer info PULSE metering-usage --json |
    jq -r '"waiting: \(.num_pending + .num_ack_pending) events"'
