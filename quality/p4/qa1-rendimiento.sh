#!/usr/bin/env bash
# QA-1 · Rendimiento en hora pico (carga, load-driven).
#   bash quality/p4/qa1-rendimiento.sh            # 3 repeticiones a RATE=5 flujos/s
#   RATE=20 REPS=3 bash quality/p4/qa1-rendimiento.sh   # variación con más carga
# Cada repetición: reset de datos → calentamiento 30 s → 2 min medidos.
source "$(dirname "$0")/lib.sh"

RATE="${RATE:-5}" REPS="${REPS:-3}" DURATION="${DURATION:-2m}" WARMUP="${WARMUP:-30s}"
NAME="${NAME:-qa1-rate${RATE}}"
describe_env | tee "$RESULTS/$NAME-entorno.txt"
wait_healthy
files=()
for i in $(seq 1 "$REPS"); do
  reset_data
  echo "[$NAME] repetición $i/$REPS: $RATE flujos/s ($((RATE * 3)) req/s), calentamiento $WARMUP, medición $DURATION"
  k6_run flujo.js "$NAME-r$i.json" RATE="$RATE" DURATION="$DURATION" WARMUP="$WARMUP" RUN_TAG="P4-$NAME-r$i" || true
  files+=("$RESULTS/$NAME-r$i.json")
done
python3 -I "$P4/summarize.py" "${files[@]}" | tee "$RESULTS/$NAME-veredicto.txt"
