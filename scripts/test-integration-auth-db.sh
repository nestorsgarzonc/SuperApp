#!/usr/bin/env bash
# S1 (back de Auth + BD de Auth, conector K1): un solo comando.
# Crea un PostgreSQL 18 efímero con Testcontainers (puerto libre), le aplica el
# mismo esquema y las mismas semillas que docker-compose (cmd/setup + dev-seeds),
# corre las pruebas S1-01..S1-10 contra el repositorio real, imprime el veredicto
# de cada una con su ID y destruye el entorno.
#
#   bash scripts/test-integration-auth-db.sh                 # toda la suite
#   bash scripts/test-integration-auth-db.sh -run 'TestS1/S1-07'
#
# Requisitos: Docker y Go 1.27+. Variable opcional: IT_POSTGRES_IMAGE.
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
AUTH="$ROOT/back/auth/ms"
LOG=$(mktemp)
trap 'rm -f "$LOG"' EXIT

cd "$AUTH"
echo "[integration] corriendo S1"
set +e
go test -tags=integration -count=1 -p 1 -timeout 15m -v "$@" ./integration/ 2>&1 | tee "$LOG"
status=${PIPESTATUS[0]}
set -e

echo
echo "Veredicto por prueba"
grep -E -- '^[[:space:]]+--- (PASS|FAIL|SKIP): Test[^/]+/S1-[^/ ]+ ' "$LOG" | sed -E 's/^[[:space:]]+--- (PASS|FAIL|SKIP): Test[^/]+\/([^ ]+) \(([0-9.]+s)\)/\1  \2  (\3)/' | sed -E 's/_/ /g'
echo
echo "PASS: $(grep -cE -- '^[[:space:]]+--- PASS: Test[^/]+/S1-[^/ ]+ ' "$LOG" || true)"
echo "FAIL: $(grep -cE -- '^[[:space:]]+--- FAIL: Test[^/]+/S1-[^/ ]+ ' "$LOG" || true)"
exit "$status"
