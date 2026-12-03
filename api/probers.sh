#!/bin/sh
# Runs three copies of the prober, like three servers would, with health ports
# 8092 to 8094 and a log each in tmp/. Ctrl-C stops all three.
go build -o bin/prober ./cmd/prober || exit 1
mkdir -p tmp
for n in 1 2 3; do
    HTTP_ADDR=:$((8091 + n)) EGRESS_ALLOW=127.0.0.1:9900 bin/prober > tmp/prober-$n.log 2>&1 &
    copies="$copies $!"
done
trap 'kill $copies' INT TERM
echo "probers: 3 copies running, logs in tmp/prober-*.log"
wait
wait
