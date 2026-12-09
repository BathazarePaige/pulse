#!/bin/sh
# L'exercice de restauration : la sauvegarde la plus récente (ou celle donnée en
# argument) revient dans une base jetable, et doit revenir entière. Un contrôle
# qui échoue fait échouer l'exercice. À lancer chaque mois, et après chaque migration lourde.
#   DRILL_ADMIN_URL=postgres://postgres:...@localhost:5432/postgres sh ops/drill.sh [dossier]
set -eu
admin=${DRILL_ADMIN_URL:-postgres://postgres:postgres@localhost:5432/postgres}
dir=${1:-tmp/backups/$(ls tmp/backups | tail -n 1)}
db=pulse_drill_$(date +%s)
start=$(date +%s)

# Le fichier est-il celui qu'on a écrit ?
expected=$(awk '{print $2}' "$dir/MANIFEST")
actual=$( (command -v sha256sum >/dev/null && sha256sum "$dir/pulse.dump" || shasum -a 256 "$dir/pulse.dump") | awk '{print $1}')
[ "$expected" = "$actual" ] || { echo "FAIL  la somme de contrôle ne correspond pas"; exit 1; }

psql "$admin" -qc "CREATE DATABASE $db OWNER pulse_owner"
trap 'psql "$admin" -qc "DROP DATABASE IF EXISTS $db WITH (FORCE)"' EXIT
drill=$(echo "$admin" | sed "s#/[^/?]*\(?.*\)\{0,1\}\$#/$db\1#")
pg_restore --no-owner --role pulse_owner --dbname "$drill" "$dir/pulse.dump"
psql "$drill" -qc "GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO pulse_app;
  REVOKE ALL ON schema_migrations FROM pulse_app;
  GRANT EXECUTE ON FUNCTION maintain_check_partitions(integer, integer) TO pulse_app;"

q() { psql "$drill" -Atc "$1"; }
failed=0
check() { if [ "$2" = "$3" ]; then echo "ok    $1"; else echo "FAIL  $1 : $2"; failed=1; fi; }

echo "      organisations $(q 'SELECT count(*) FROM organizations'), utilisateurs $(q 'SELECT count(*) FROM users')," \
  "moniteurs $(q 'SELECT count(*) FROM monitors'), vérifications $(q 'SELECT count(*) FROM check_results')"
check "toutes les migrations sont là" "$(q 'SELECT count(*) FROM schema_migrations')" "$(ls migrations/*.sql | wc -l | tr -d ' ')"
check "la Row-Level Security est forcée partout où elle doit l'être" \
  "$(q "SELECT count(*) FROM pg_class WHERE relrowsecurity AND NOT relforcerowsecurity AND relnamespace = 'public'::regnamespace AND relkind IN ('r', 'p')")" 0
check "chaque moniteur a son organisation" \
  "$(q 'SELECT count(*) FROM monitors m LEFT JOIN organizations o ON o.id = m.tenant_id WHERE o.id IS NULL')" 0
check "pulse_app ne voit rien sans organisation" \
  "$(psql "$drill" -qAt -c "SET ROLE pulse_app" -c "SELECT count(*) FROM monitors")" 0
check "les partitions des prochains jours existent" \
  "$(q "SELECT to_regclass('check_results_' || to_char(current_date + 1, 'YYYYMMDD')) IS NOT NULL")" t
echo "exercice terminé en $(($(date +%s) - start)) s"
exit $failed
