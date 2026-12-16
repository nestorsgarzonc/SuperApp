# Funciones comunes de las pruebas no funcionales (entrega 4).
# Uso: source quality/p4/lib.sh  (desde la raíz del repositorio)
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
P4="$ROOT/quality/p4"
RESULTS="${RESULTS:-$P4/results}"
NETWORK="${NETWORK:-superapp_default}"
mkdir -p "$RESULTS"

compose() { docker compose --project-directory "$ROOT" -f "$ROOT/docker-compose.yml" "$@"; }

# Reinicia los datos de prueba antes de cada corrida: borra lo que crearon las
# corridas anteriores (visitantes P4-*), sus registros y avisos, y vacía Redis
# (contadores de rate limit y sesiones revocadas). Los datos demo no se tocan.
reset_data() {
  compose exec -T postgres psql -q -U postgres -d control_de_accesos -c "
    DELETE FROM access_logs WHERE visitor_name LIKE 'P4-%';
    DELETE FROM access_grants WHERE visitor_name LIKE 'P4-%';" >/dev/null
  compose exec -T postgres psql -q -U postgres -d notificaciones -c "
    DELETE FROM notifications WHERE body LIKE '%P4-%' OR title LIKE '%P4-%';" >/dev/null
  compose exec -T redis redis-cli FLUSHDB >/dev/null
  echo "[reset] datos P4-* borrados y Redis vacío"
}

# Espera a que el gateway responda /healthz.
wait_healthy() {
  for _ in $(seq 1 120); do
    curl -fsS "http://localhost:${GATEWAY_PORT:-8080}/healthz" >/dev/null 2>&1 && return 0
    sleep 1
  done
  echo "el gateway no respondió en 120 s" >&2; return 1
}

# Corre un script de k6 en un contenedor dentro de la red del sistema.
# k6_run <script> <archivo-resumen.json> [VAR=valor ...]
k6_run() {
  local script="$1" summary="$2"; shift 2
  local envs=()
  for kv in "$@"; do envs+=(-e "$kv"); done
  docker run --rm --network "$NETWORK" -v "$P4/k6:/scripts:ro" -v "$RESULTS:/results" \
    "${envs[@]}" grafana/k6:latest run --quiet --summary-export "/results/$summary" "/scripts/$script"
}

# Descripción del entorno de medición, para el reporte.
describe_env() {
  echo "fecha: $(date '+%Y-%m-%d %H:%M %Z')"
  echo "commit: $(git -C "$ROOT" rev-parse --short HEAD) ($(git -C "$ROOT" branch --show-current))"
  echo "máquina: $(sysctl -n machdep.cpu.brand_string 2>/dev/null || uname -m), $(( $(sysctl -n hw.memsize 2>/dev/null || echo 0) / 1073741824 )) GB RAM, $(sysctl -n hw.ncpu 2>/dev/null || nproc) CPU"
  echo "docker: $(docker info --format '{{.ServerVersion}} · {{.NCPU}} CPU · {{.MemTotal}}' | awk '{ $NF = sprintf("%.1f GB", $NF/1073741824); print }')"
  echo "rate limit: público ${RATE_LIMIT_PUBLIC_PER_MIN:-60}/min por IP · usuario ${RATE_LIMIT_USER_PER_MIN:-300}/min"
}
