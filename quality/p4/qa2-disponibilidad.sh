#!/usr/bin/env bash
# QA-2 · Disponibilidad de la portería cuando notificaciones falla (inyección de fallas).
#   bash quality/p4/qa2-disponibilidad.sh                # falla "pause" (el servicio no responde)
#   FAULT=stop bash quality/p4/qa2-disponibilidad.sh     # falla "stop" (el servicio no existe)
# Carga constante de flujos (crear, validar, listar). A los FAULT_AT s de la fase
# medida se congela el contenedor de notificaciones durante FAULT_FOR s.
source "$(dirname "$0")/lib.sh"

RATE="${RATE:-2}" REPS="${REPS:-3}" FAULT="${FAULT:-pause}"
FAULT_AT="${FAULT_AT:-30}" FAULT_FOR="${FAULT_FOR:-30}" WARMUP="${WARMUP:-15s}"
DURATION="$(( FAULT_AT + FAULT_FOR + 30 ))s"
NAME="${NAME:-qa2-$FAULT}"
describe_env | tee "$RESULTS/$NAME-entorno.txt"
wait_healthy

warmup_s="${WARMUP%s}"
# Cada pase validado debe producir el aviso «Visitante en portería» al
# residente (crear el pase no avisa a nadie: lo crea el propio residente).
# Esperados = pases en estado USED de la corrida; entregados = pases distintos
# con ese aviso en la bandeja (un aviso puede ir a varios residentes).
notif_count() {
  local expected got
  expected=$(compose exec -T postgres psql -At -U postgres -d control_de_accesos -c \
    "SELECT count(*) FROM access_grants WHERE visitor_name LIKE '$1-%' AND status = 'USED'")
  got=$(compose exec -T postgres psql -At -U postgres -d notificaciones -c \
    "SELECT count(DISTINCT data->>'grant_id') FROM notifications WHERE data->>'event' = 'grant_validated' AND body LIKE '%$1-%'")
  echo "avisos esperados=$expected entregados=$got perdidos=$(( expected - got ))"
}
files=()
for i in $(seq 1 "$REPS"); do
  reset_data
  tag="P4-$NAME-r$i"
  echo "[$NAME] repetición $i/$REPS: $RATE flujos/s; falla '$FAULT' de notificaciones en t=${FAULT_AT}s por ${FAULT_FOR}s"
  k6_run flujo.js "$NAME-r$i.json" RATE="$RATE" DURATION="$DURATION" WARMUP="$WARMUP" \
    FAULT_AT="$FAULT_AT" FAULT_FOR="$FAULT_FOR" RUN_TAG="$tag" &
  k6pid=$!
  sleep $(( warmup_s + FAULT_AT + 3 ))   # +3 s: arranque del contenedor de k6
  if [ "$FAULT" = pause ]; then compose pause notificaciones >/dev/null; else compose stop notificaciones >/dev/null; fi
  echo "[$NAME] $(date +%T) notificaciones: $FAULT"
  sleep "$FAULT_FOR"
  if [ "$FAULT" = pause ]; then compose unpause notificaciones >/dev/null; else compose start notificaciones >/dev/null; fi
  echo "[$NAME] $(date +%T) notificaciones: restablecido"
  wait "$k6pid" || true
  sleep 10   # los avisos pendientes terminan sus reintentos
  echo "[$NAME] $tag: $(notif_count "$tag")" | tee -a "$RESULTS/$NAME-avisos.txt"
  files+=("$RESULTS/$NAME-r$i.json")
done
python3 -I "$P4/summarize.py" "${files[@]}" | tee "$RESULTS/$NAME-veredicto.txt"
