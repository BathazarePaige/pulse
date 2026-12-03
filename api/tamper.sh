#!/bin/sh
# What whoever owns the database can do to a trail: as the superuser, with
# the triggers off for one transaction. $1 is the organization's ID.
#   change N   makes entry N say somebody else did it
#   remove N   takes entry N out
#   insert N   slips a made-up entry in at N, and moves the rest down
#   rewrite N  changes entry N, and works out every hash after it again
#   undo       puts the trail back the way it was before the first of these
org=$1 seq=$3
case $2 in
change) sql="UPDATE entries SET actor_name = 'ada@acme.test',
    body = convert_to(regexp_replace(convert_from(body, 'UTF8'),
        '\"actor\":\{[^}]*\}', '\"actor\":{\"kind\":\"person\",\"id\":\"ada\",\"name\":\"ada@acme.test\"}'), 'UTF8')
    WHERE tenant_id = '$org' AND seq = $seq;" ;;
remove) sql="DELETE FROM entries WHERE tenant_id = '$org' AND seq = $seq;" ;;
insert) sql="UPDATE entries SET seq = seq + 1000000 WHERE tenant_id = '$org' AND seq >= $seq;
    UPDATE entries SET seq = seq - 999999 WHERE tenant_id = '$org' AND seq > 1000000;
    INSERT INTO entries (id, tenant_id, seq, occurred_at, action, actor_id, actor_name, target_id,
        body, prev_hash, hash)
    SELECT uuidv7(), tenant_id, $seq, occurred_at, 'member.removed', 'ada', 'ada@acme.test', 'grace',
        b, hash, sha256(hash || b)
    FROM entries, convert_to('{\"seq\":$seq,\"action\":\"member.removed\"}', 'UTF8') AS b
    WHERE tenant_id = '$org' AND seq = $seq - 1;" ;;
rewrite) sql="UPDATE entries SET actor_name = 'ada@acme.test',
    body = convert_to(regexp_replace(convert_from(body, 'UTF8'),
        '\"actor\":\{[^}]*\}', '\"actor\":{\"kind\":\"person\",\"id\":\"ada\",\"name\":\"ada@acme.test\"}'), 'UTF8')
    WHERE tenant_id = '$org' AND seq = $seq;
    DO \$\$
    DECLARE r record; prev bytea;
    BEGIN
        SELECT hash INTO prev FROM entries WHERE tenant_id = '$org' AND seq = $seq - 1;
        FOR r IN SELECT seq, body FROM entries WHERE tenant_id = '$org' AND seq >= $seq ORDER BY seq LOOP
            UPDATE entries SET prev_hash = prev, hash = sha256(prev || r.body)
                WHERE tenant_id = '$org' AND seq = r.seq RETURNING hash INTO prev;
        END LOOP;
        UPDATE heads SET hash = prev WHERE tenant_id = '$org';
    END \$\$;" ;;
undo) sql="DELETE FROM entries WHERE tenant_id = '$org';
    DELETE FROM checkpoints c USING kept_heads k
    WHERE c.tenant_id = '$org' AND k.tenant_id = c.tenant_id AND c.seq > k.seq;
    INSERT INTO entries SELECT * FROM kept_entries WHERE tenant_id = '$org';
    UPDATE heads h SET seq = k.seq, hash = k.hash FROM kept_heads k
    WHERE h.tenant_id = k.tenant_id AND k.tenant_id = '$org';" ;;
*) echo "usage: tamper.sh <org> change|remove|insert|rewrite <seq> | undo" >&2; exit 2 ;;
esac
# A copy of the truth first, once, so undo has something to go back to.
keep="SET client_min_messages = warning;
    CREATE TABLE IF NOT EXISTS kept_entries AS SELECT * FROM entries;
    CREATE TABLE IF NOT EXISTS kept_heads AS SELECT * FROM heads;"
docker compose exec -T postgres psql -q -U pulse -d audit -v ON_ERROR_STOP=1 \
    -c "$keep" -c "BEGIN; SET LOCAL session_replication_role = replica; $sql COMMIT;"
