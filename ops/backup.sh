#!/bin/sh
# Sauvegarde la base dans tmp/backups/<heure UTC>/pulse.dump, au format compressé
# de Postgres, avec un MANIFEST (taille et SHA-256). L'hébergeur fait déjà ses
# propres sauvegardes (PITR) : celle-ci est une copie à soi, hors de chez lui.
# Le rôle doit lire par-dessus la Row-Level Security (BYPASSRLS) : pulse_backup, ou l'admin de l'hébergeur.
#   BACKUP_DATABASE_URL=postgres://pulse_backup:...@hôte/pulse sh ops/backup.sh
set -eu
url=${BACKUP_DATABASE_URL:-postgres://pulse_backup:backup@localhost:5432/pulse}
dir=tmp/backups/$(date -u +%Y%m%dT%H%M%SZ)
mkdir -p "$dir"
# --no-owner et --no-privileges : la restauration fixe elle-même propriétaires et droits.
pg_dump --format custom --no-owner --no-privileges --dbname "$url" --file "$dir/pulse.dump"
cd "$dir"
sum=$(command -v sha256sum >/dev/null && sha256sum pulse.dump || shasum -a 256 pulse.dump)
echo "$(wc -c < pulse.dump | tr -d ' ') $sum" > MANIFEST
echo "$dir : $(du -h pulse.dump | cut -f1)"
