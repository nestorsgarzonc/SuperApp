#!/usr/bin/env bash
# Adecuación de S1 (K1: repositorio de Auth ↔ PostgreSQL): inyecta cada defecto
# en el repositorio, corre la suite S1 con el defecto y lista las pruebas que lo
# detectaron (las que fallan). Restaura el archivo al terminar.
#
#   bash scripts/inject-defects-s1.sh            # todos
#   bash scripts/inject-defects-s1.sh DF-S1-1    # uno
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
USERS="$ROOT/back/auth/ms/internal/infrastructure/repository/postgres/user_repository.go"

declare -A FILE DESC EXPR
FILE[DF-S1-1]=$USERS; DESC[DF-S1-1]='búsqueda no normalizada: UserByEmail consulta la columna email en vez de email_normalized'
EXPR[DF-S1-1]='s/FROM auth_users WHERE email_normalized=\$1/FROM auth_users WHERE email=$1/'

ids=("$@"); [ ${#ids[@]} -eq 0 ] && ids=(DF-S1-1)
summary=()
for id in "${ids[@]}"; do
	f=${FILE[$id]}
	cp "$f" "$f.orig"
	trap 'mv -f "'"$f"'.orig" "'"$f"'"' EXIT
	sed -i.bak -E "${EXPR[$id]}" "$f" && rm -f "$f.bak"
	if cmp -s "$f" "$f.orig"; then echo "[$id] el defecto no se aplicó" >&2; mv -f "$f.orig" "$f"; trap - EXIT; exit 1; fi
	echo "════ $id: ${DESC[$id]}"
	out=$(bash "$ROOT/scripts/test-integration-auth-db.sh" 2>&1 || true)
	mv -f "$f.orig" "$f"; trap - EXIT
	detected=$(echo "$out" | grep -E '^FAIL  S1-' | awk '{print $2}' | sort -u | paste -sd' ' -)
	echo "$out" | sed -n '/^Veredicto por prueba/,$p'
	summary+=("$id → ${detected:-NO DETECTADO}")
done
echo
echo "Resumen (pruebas que detectaron cada defecto)"
printf '  %s\n' "${summary[@]}"
