#!/bin/sh
# ClickHouse stalls for a moment, and while our insert waits, NATS dies. The
# insert goes through, and its acks have nowhere to go. Then NATS comes back.
docker compose --progress quiet pause clickhouse
sleep 2
docker compose --progress quiet kill nats
docker compose --progress quiet unpause clickhouse
sleep 2
docker compose --progress quiet start nats
