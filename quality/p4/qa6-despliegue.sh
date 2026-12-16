#!/usr/bin/env bash
# QA-6 · Desplegabilidad: publicar una versión nueva de UN microservicio con el
# sistema en uso (basado en cambios).
#   bash quality/p4/qa6-despliegue.sh                       # control-de-accesos, 3 repeticiones
#   SERVICE=notificaciones bash quality/p4/qa6-despliegue.sh
# Cada repetición: sonda de los 3 servicios → cambio trivial de versión en el
# servicio (archivo de versión en su contexto de build) → docker compose up -d --build --no-deps --force-recreate
# → espera a que esté sano → detiene la sonda.
# Umbral (supuesto): ≤ 120 s, 0 fallas en el servicio que se despliega y en los demás.
source "$(dirname "$0")/lib.sh"

SERVICE="${SERVICE:-control-de-accesos}" REPS="${REPS:-3}"
NAME="${NAME:-qa6-$SERVICE}"
case "$SERVICE" in
  control-de-accesos) CONTEXT="$ROOT/back/control-de-accesos/ms" ;;
  notificaciones) CONTEXT="$ROOT/back/notificaciones/ms" ;;
  auth) CONTEXT="$ROOT/back/auth/ms" ;;
  api-gateway) CONTEXT="$ROOT/back/api-gateway" ;;
  *) echo "servicio desconocido: $SERVICE" >&2; exit 2 ;;
esac
trap 'rm -f "$CONTEXT/p4-version.txt"' EXIT
health() { docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "superapp-$SERVICE-1" 2>/dev/null || echo none; }
describe_env | tee "$RESULTS/$NAME-entorno.txt"
wait_healthy
: >"$RESULTS/$NAME-tiempos.txt"
for i in $(seq 1 "$REPS"); do
  reset_data
  node "$P4/sonda.mjs" "$RESULTS/$NAME-r$i.json" &
  probe=$!
  sleep 5
  # El cambio: una versión nueva del servicio. Un archivo nuevo en su contexto
  # de build invalida la caché desde COPY, así que el código se compila otra
  # vez, como con un cambio real; --force-recreate reemplaza el contenedor.
  echo "p4-$(date +%s)" >"$CONTEXT/p4-version.txt"
  start=$(python3 -c 'import time;print(time.time())')
  compose up -d --build --no-deps --force-recreate "$SERVICE" >/dev/null 2>&1
  until [ "$(health)" = healthy ] || { [ "$(health)" = running ] && sleep 2; }; do sleep 0.25; done
  end=$(python3 -c 'import time;print(time.time())')
  rm -f "$CONTEXT/p4-version.txt"
  sleep 5
  kill -TERM "$probe"; wait "$probe" || true
  secs=$(python3 -c "print(round($end - $start, 1))")
  echo "repetición $i: despliegue de $SERVICE en ${secs} s" | tee -a "$RESULTS/$NAME-tiempos.txt"
done
python3 -I - "$SERVICE" "$RESULTS/$NAME-tiempos.txt" "$RESULTS"/"$NAME"-r*.json <<'EOF' | tee "$RESULTS/$NAME-veredicto.txt"
import json, re, sys
service, times_file, *runs = sys.argv[1:]
MAX_DEPLOY_S, MAX_DOWN_S = 120, 0
times = [float(m) for m in re.findall(r"en ([\d.]+) s", open(times_file).read())]
ok_all = True
print(f"{'corrida':<10}{'despliegue (s)':>15}{'sin servicio (s)':>18}{'fallas otros':>14}  veredicto")
for t, path in zip(times, runs):
    s = json.load(open(path))
    down = s[service]["ventana_sin_servicio_s"]
    others = sum(v["fallas"] for k, v in s.items() if k != service)
    ok = t <= MAX_DEPLOY_S and down <= MAX_DOWN_S and others == 0
    ok_all &= ok
    print(f"{path.rsplit('-', 1)[-1].removesuffix('.json'):<10}{t:>15.1f}{down:>18.2f}{others:>14}  {'PASA' if ok else 'NO PASA'}")
print("\nVeredicto global:", "PASA" if ok_all else "NO PASA")
EOF
