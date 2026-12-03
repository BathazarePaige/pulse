#!/bin/sh
# Reads the backup $1 the way anybody holding the files could: every column
# whose name says secret, in every table, with how many values it holds and
# the last one.
for f in tmp/backups/$1/*.sql; do
    awk -v db=$(basename $f .sql) '
    function report() {
        for (k = 1; k <= m; k++)
            if (count[k]) printf "%-9s %-38s %5d  %s\n", db, table "." cols[w[k]], count[k], last[k]
    }
    /^COPY public\./ {
        table = $2; sub(/^public\./, "", table)
        head = $0; sub(/^[^(]*\(/, "", head); sub(/\) FROM stdin;$/, "", head)
        n = split(head, cols, ", ")
        m = 0
        for (i = 1; i <= n; i++) if (cols[i] ~ /secret/) { w[++m] = i; count[m] = 0; last[m] = "" }
        copying = m > 0
        next
    }
    copying && /^\\\.$/ { report(); copying = 0; next }
    copying {
        split($0, v, "\t")
        for (k = 1; k <= m; k++) {
            if (v[w[k]] == "\\N") continue
            count[k]++; last[k] = substr(v[w[k]], 1, 44)
        }
    }' $f
done
