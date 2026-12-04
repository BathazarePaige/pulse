#!/bin/sh
# Starts monitor again on its own, the way api/stack.sh starts it, after it
# was stopped. It keeps this terminal, its PID goes to tmp/monitor.pid, and
# it logs where it always does. Ctrl-C stops it.
export OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318
echo $$ > tmp/monitor.pid
echo "monitor: started again"
DATABASE_URL="postgres://monitor_app:monitor_app@localhost:5432/monitor?pool_max_conns=16" \
    DEBUG_ADDR=127.0.0.1:6062 EGRESS_ALLOW=127.0.0.1:9900 exec bin/monitor >> tmp/monitor.log 2>&1
