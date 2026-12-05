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

# Compatible con el bash 3.2 de macOS (sin arreglos asociativos).
defect() { # defect <id> <file|desc|expr>
	case "$1:$2" in
	DF-S4-1:file) echo "$NOTIFIER" ;;
	DF-S4-1:desc) echo 'campo renombrado: CA envía "recipients" en vez de "user_ids"' ;;
	DF-S4-1:expr) echo 's/`json:"user_ids"`/`json:"recipients"`/' ;;
	DF-S4-2:file) echo "$NOTIFIER" ;;
	DF-S4-2:desc) echo 'formato cambiado: CA envía la categoría en minúsculas ("access")' ;;
	DF-S4-2:expr) echo 's/CategoryAccess  = "ACCESS"/CategoryAccess  = "access"/' ;;
	DF-S4-3:file) echo "$NOTIF_MODELS" ;;
	DF-S4-3:desc) echo 'límite reducido de un solo lado: notificaciones acepta 4999 destinatarios, no 5000' ;;
	DF-S4-3:expr) echo 's/const maxRecipients = 5000/const maxRecipients = 4999/' ;;
	DF-S4-4:file) echo "$NOTIFIER" ;;
	DF-S4-4:desc) echo 'sin reintento: CA no reintenta ante error de red o timeout' ;;
	DF-S4-4:expr) echo '/c\.http\.Do\(req\)/{n;n;s/return true, err/return false, err/}' ;;
	*) echo "defecto desconocido: $1" >&2; return 1 ;;
	esac
}

ids=("$@"); [ ${#ids[@]} -eq 0 ] && ids=(DF-S4-1 DF-S4-2 DF-S4-3 DF-S4-4)
summary=()
for id in "${ids[@]}"; do
	f=$(defect "$id" file)
	cp "$f" "$f.orig"
	trap 'mv -f "'"$f"'.orig" "'"$f"'"' EXIT
	sed -i.bak -E "$(defect "$id" expr)" "$f" && rm -f "$f.bak"
	if cmp -s "$f" "$f.orig"; then echo "[$id] el defecto no se aplicó" >&2; mv -f "$f.orig" "$f"; trap - EXIT; exit 1; fi
	echo "════ $id: $(defect "$id" desc)"
	out=$(bash "$ROOT/scripts/test-integration-ca-notif.sh" 2>&1 || true)
	mv -f "$f.orig" "$f"; trap - EXIT
	detected=$(echo "$out" | grep -E '^FAIL  S4-' | awk '{print $2}' | sort -u | paste -sd' ' -)
	echo "$out" | sed -n '/^Veredicto por prueba/,$p'
	summary+=("$id → ${detected:-NO DETECTADO}")
done
echo
echo "Resumen (pruebas que detectaron cada defecto)"
printf '  %s\n' "${summary[@]}"
