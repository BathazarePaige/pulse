#!/bin/sh
# A month of usage for a thousand made-up organizations, straight from
# ClickHouse's own number generator: thirty million checks and a few emails.
# It goes through the same insert path, so the trigger adds it all up too.
sh api/ch.sh --multiquery <<'SQL'
INSERT INTO usage_events (tenant_id, meter, at, id, quantity)
SELECT
    toUUID('00000000-0000-4000-8000-' || leftPad(toString(number % 1000), 12, '0')),
    if(number % 500 = 0, 'emails', 'checks'),
    now() - toIntervalSecond(intDiv(number, 1000) * 86),
    generateUUIDv7(number),
    1
FROM numbers(30000000);
SELECT formatReadableQuantity(sum(rows)) AS events, formatReadableSize(sum(bytes_on_disk)) AS on_disk
FROM system.parts WHERE table = 'usage_events' AND active;
SQL
