#!/usr/bin/env bash
# S3 (front ↔ gateway) · inyección de defectos en la interacción.
#
# Para cada defecto: cambia el lado del front del conector, corre la suite de
# integración (entorno efímero nuevo) y lista qué pruebas lo detectaron; luego
# restaura el archivo, pase lo que pase.
#
#   bash scripts/inject-defects-s3.sh            # todos
#   bash scripts/inject-defects-s3.sh DF-S3-1    # uno
set -uo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
FRONT="$ROOT/front"
WORK=$(mktemp -d)
trap 'restore_all; rm -rf "$WORK"' EXIT

backups=()
backup() { cp "$1" "$WORK/$(echo "$1" | tr / _)"; backups+=("$1"); }
restore_all() { for f in "${backups[@]:-}"; do [ -n "$f" ] && cp "$WORK/$(echo "$f" | tr / _)" "$f"; done; backups=(); }

# id | archivo | descripción | python que aplica el cambio (recibe la ruta)
apply() {
	case "$1" in
	DF-S3-1) # formato de fecha: hora local sin zona ni "T" ("2026-12-03 10:00")
		f="$FRONT/src/shared/format.ts"; backup "$f"
		python3 -I -c 'import sys;p=sys.argv[1];s=open(p).read();o="new Date(`${day}T${time}`).toISOString()";assert o in s;open(p,"w").write(s.replace(o,"`${day} ${time}`"))' "$f" ;;
	DF-S3-2) # campo renombrado en el cuerpo de validación: qr_code → code
		f="$FRONT/src/modules/control-de-accesos/api.ts"; backup "$f"
		python3 -I -c 'import sys;p=sys.argv[1];s=open(p).read();o="method: '"'"'QR'"'"', qr_code:";assert o in s;open(p,"w").write(s.replace(o,"method: '"'"'QR'"'"', code:"))' "$f" ;;
	*) echo "defecto desconocido: $1" >&2; return 1 ;;
	esac
}

describe() {
	case "$1" in
	DF-S3-1) echo "valid_from/valid_until salen como 'AAAA-MM-DD HH:MM' (sin zona) en vez de ISO 8601 UTC" ;;
	DF-S3-2) echo "POST /access-grants/validate envía 'code' en vez de 'qr_code'" ;;
	esac
}

if [ $# -eq 0 ]; then DEFECTS=(DF-S3-1 DF-S3-2); else DEFECTS=("$@"); fi
summary=""
for d in "${DEFECTS[@]}"; do
	echo "== $d: $(describe "$d")"
	apply "$d" || exit 1
	log="$WORK/$d.log"
	(cd "$FRONT" && npm run test:integration >"$log" 2>&1)
	failed=$(grep -E '^[[:space:]]+(×|✗)' "$log" | sed -E 's/^[[:space:]]+(×|✗) //; s/ [0-9]+ms$//' | sed -E 's/.* > //' | awk '{print $1}' | sort -u | tr '\n' ' ')
	restore_all
	if [ -n "$failed" ]; then
		echo "   DETECTADO por: $failed"
		summary+="$d | detectado | $failed"$'\n'
	else
		echo "   NO DETECTADO (todas las pruebas pasaron)"
		summary+="$d | no detectado |"$'\n'
	fi
done
echo
echo "Resumen"
printf '%s' "$summary"
