#!/usr/bin/env bash
# QA-3 · Seguridad. Dos partes:
#   1. Ataque de fuerza bruta reproducible (qa3-fuerza-bruta.mjs): el exploit.
#   2. Escaneo pasivo con OWASP ZAP (baseline) sobre la UI y el gateway; cada
#      alerta se clasifica a mano como confirmada o falso positivo en el documento.
#   bash quality/p4/qa3-seguridad.sh            # REPS=3 corridas del ataque + ZAP
#   SKIP_ZAP=1 bash quality/p4/qa3-seguridad.sh
source "$(dirname "$0")/lib.sh"

REPS="${REPS:-3}"
describe_env | tee "$RESULTS/qa3-entorno.txt"
wait_healthy
for i in $(seq 1 "$REPS"); do
  reset_data
  echo "[qa3] repetición $i/$REPS"
  RESULTS="$RESULTS" NAME="qa3-r$i" node "$P4/qa3-fuerza-bruta.mjs" | tee "$RESULTS/qa3-r$i.txt" || true
done

if [ -z "${SKIP_ZAP:-}" ]; then
  for target in "http://front:80" "http://api-gateway:8080/api/v1/auth/login"; do
    label=$(echo "$target" | sed -E 's#http://([a-z-]+).*#\1#')
    echo "[qa3] ZAP baseline contra $target"
    docker run --rm --network "$NETWORK" -v "$RESULTS:/zap/wrk:rw" zaproxy/zap-stable \
      zap-baseline.py -t "$target" -J "zap-$label.json" -r "zap-$label.html" -I >"$RESULTS/zap-$label.txt" 2>&1 || true
    grep -E "^(WARN|FAIL)" "$RESULTS/zap-$label.txt" || echo "  sin alertas WARN/FAIL"
  done
fi
