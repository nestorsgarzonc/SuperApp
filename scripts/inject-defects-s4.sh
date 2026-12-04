#!/usr/bin/env bash
# Adecuación de S4 (K4: control-de-accesos ↔ notificaciones): inyecta cada
# defecto en la interacción, corre la suite S4 con el defecto y lista las
# pruebas que lo detectaron (las que fallan). Restaura el archivo al terminar.
#
#   bash scripts/inject-defects-s4.sh            # todos
#   bash scripts/inject-defects-s4.sh DF-S4-2    # uno
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
NOTIFIER="$ROOT/back/control-de-accesos/ms/internal/notifier/notifier.go"
NOTIF_MODELS="$ROOT/back/notificaciones/ms/internal/features/notifications/models.go"
export IT_BIN_DIR=${IT_BIN_DIR:-$(mktemp -d)}

declare -A FILE DESC EXPR
FILE[DF-S4-1]=$NOTIFIER;     DESC[DF-S4-1]='campo renombrado: CA envía "recipients" en vez de "user_ids"'
EXPR[DF-S4-1]='s/`json:"user_ids"`/`json:"recipients"`/'
FILE[DF-S4-2]=$NOTIFIER;     DESC[DF-S4-2]='formato cambiado: CA envía la categoría en minúsculas ("access")'
EXPR[DF-S4-2]='s/CategoryAccess  = "ACCESS"/CategoryAccess  = "access"/'
FILE[DF-S4-3]=$NOTIF_MODELS; DESC[DF-S4-3]='límite reducido de un solo lado: notificaciones acepta 4999 destinatarios, no 5000'
EXPR[DF-S4-3]='s/const maxRecipients = 5000/const maxRecipients = 4999/'
FILE[DF-S4-4]=$NOTIFIER;     DESC[DF-S4-4]='sin reintento: CA no reintenta ante error de red o timeout'
EXPR[DF-S4-4]='/c\.http\.Do\(req\)/{n;n;s/return true, err/return false, err/}'

ids=("$@"); [ ${#ids[@]} -eq 0 ] && ids=(DF-S4-1 DF-S4-2 DF-S4-3 DF-S4-4)
summary=()
for id in "${ids[@]}"; do
	f=${FILE[$id]}
	cp "$f" "$f.orig"
	trap 'mv -f "'"$f"'.orig" "'"$f"'"' EXIT
	sed -i -E "${EXPR[$id]}" "$f"
	if cmp -s "$f" "$f.orig"; then echo "[$id] el defecto no se aplicó" >&2; mv -f "$f.orig" "$f"; trap - EXIT; exit 1; fi
	echo "════ $id: ${DESC[$id]}"
	out=$(bash "$ROOT/scripts/test-integration-ca-notif.sh" 2>&1 || true)
	mv -f "$f.orig" "$f"; trap - EXIT
	detected=$(echo "$out" | grep -E '^FAIL  S4-' | awk '{print $2}' | sort -u | paste -sd' ' -)
	echo "$out" | sed -n '/^Veredicto por prueba/,$p'
	summary+=("$id → ${detected:-NO DETECTADO}")
done
echo
echo "Resumen (pruebas que detectaron cada defecto)"
printf '  %s\n' "${summary[@]}"
