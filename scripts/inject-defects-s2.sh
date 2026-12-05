#!/usr/bin/env bash
# S2 y K6/K7 · inyección de defectos en las interacciones.
#
# Para cada defecto: cambia un lado del conector, corre la suite de
# integración (entorno efímero nuevo, imágenes reconstruidas) y lista qué
# pruebas lo detectaron; luego restaura el archivo, pase lo que pase.
#
#   bash scripts/inject-defects-s2.sh            # todos
#   bash scripts/inject-defects-s2.sh DF-S2-1    # uno
set -uo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
WORK=$(mktemp -d)
trap 'restore_all; rm -rf "$WORK"' EXIT

backups=()
backup() { cp "$1" "$WORK/$(echo "$1" | tr / _)"; backups+=("$1"); }
restore_all() { for f in "${backups[@]:-}"; do [ -n "$f" ] && cp "$WORK/$(echo "$f" | tr / _)" "$f"; done; backups=(); }

# replace <archivo> <texto original> <texto nuevo>: falla si el original no está.
replace() {
	python3 -I - "$1" "$2" "$3" <<'PY'
import sys
path, old, new = sys.argv[1:4]
src = open(path).read()
if old not in src:
    sys.exit(f"no se encontró el texto a cambiar en {path}: {old!r}")
open(path, "w").write(src.replace(old, new, 1))
PY
}

apply() {
	case "$1" in
	DF-K67-1) # formato: el gateway firma el contexto del conjunto con los campos en otro orden
		f="$ROOT/back/api-gateway/internal/gateway/gateway.go"; backup "$f"
		replace "$f" 'mac.Write([]byte(userID + "\n" + tenantID + "\n" + timestamp))' 'mac.Write([]byte(tenantID + "\n" + userID + "\n" + timestamp))' ;;
	DF-K67-2) # formato: el gateway busca la revocación con otra clave de Redis
		f="$ROOT/back/api-gateway/internal/revocation/revocation.go"; backup "$f"
		replace "$f" 'const KeyPrefix = "auth:revoked:sid:"' 'const KeyPrefix = "auth:revoked:session:"' ;;
	DF-S2-1) # campo renombrado: control-de-accesos responde "rol" en vez de "role"
		f="$ROOT/back/control-de-accesos/ms/internal/membership/membership.go"; backup "$f"
		replace "$f" 'map[string]string{"role": role}' 'map[string]string{"rol": role}' ;;
	*) echo "defecto desconocido: $1" >&2; return 1 ;;
	esac
}

describe() {
	case "$1" in
	DF-K67-1) echo "gateway: X-Gateway-Signature = HMAC(tenantId\\nuserId\\nts) en vez de HMAC(userId\\ntenantId\\nts)" ;;
	DF-K67-2) echo "gateway: busca auth:revoked:session:<sid> en vez de auth:revoked:sid:<sid>" ;;
	DF-S2-1) echo "control-de-accesos: la consulta del rol responde {data: {rol}} en vez de {data: {role}}" ;;
	esac
}

if [ $# -eq 0 ]; then DEFECTS=(DF-K67-1 DF-K67-2 DF-S2-1); else DEFECTS=("$@"); fi
summary=""
for d in "${DEFECTS[@]}"; do
	echo "== $d: $(describe "$d")"
	apply "$d" || exit 1
	log="$WORK/$d.log"
	bash "$ROOT/scripts/test-integration-gateway.sh" >"$log" 2>&1
	failed=$(grep -E -- '^[[:space:]]+--- FAIL: Test[^/]+/' "$log" | sed -E 's/.*--- FAIL: Test[^/]+\/([^_ ]+).*/\1/' | sort -u | tr '\n' ' ')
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
