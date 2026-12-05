#!/usr/bin/env bash
# S2 (gateway ↔ control-de-accesos) y K6/K7 (gateway ↔ auth, fuera de las 4 sub-estructuras): un solo comando.
# Construye las imágenes de auth y control-de-accesos, crea el entorno efímero
# (Testcontainers), corre las pruebas, imprime el veredicto de cada una con su
# ID y destruye el entorno.
#
#   bash scripts/test-integration-gateway.sh              # toda la suite
#   bash scripts/test-integration-gateway.sh -run 'TestS2'  # filtro de go test
#
# Requisitos: Docker y Go 1.24+.
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
GW="$ROOT/back/api-gateway"
LOG=$(mktemp)
trap 'rm -f "$LOG"' EXIT

export DOCKER_BUILDKIT=1
echo "[integration] construyendo imágenes (la primera vez tarda unos minutos)"
docker build -q -t superapp-it/auth-init:local -f "$ROOT/back/auth/db/Dockerfile.init" "$ROOT/back/auth" >/dev/null
docker build -q -t superapp-it/auth:local "$ROOT/back/auth/ms" >/dev/null
docker build -q -t superapp-it/ca-migrate:local -f "$ROOT/back/control-de-accesos/db/Dockerfile.migrate" "$ROOT/back/control-de-accesos" >/dev/null
docker build -q --build-arg GO_TAGS=dev -t superapp-it/ca:local "$ROOT/back/control-de-accesos/ms" >/dev/null

cd "$GW"
if ! grep -q 'testcontainers/testcontainers-go ' go.sum 2>/dev/null; then
	echo "[integration] agregando testcontainers-go al módulo (solo la primera vez)"
	go get github.com/testcontainers/testcontainers-go@v0.35.0 >/dev/null
	go mod tidy
fi

echo "[integration] corriendo S2 y K6/K7"
set +e
go test -tags=integration -count=1 -p 1 -timeout 20m -v "$@" ./integration/ 2>&1 | tee "$LOG"
status=${PIPESTATUS[0]}
set -e

echo
echo "Veredicto por prueba"
grep -E -- '^[[:space:]]+--- (PASS|FAIL|SKIP): Test[^/]+/' "$LOG" | sed -E 's/^[[:space:]]+--- (PASS|FAIL|SKIP): Test[^/]+\/([^ ]+) \(([0-9.]+s)\)/\1  \2  (\3)/' | sed -E 's/_/ /g'
echo
grep -cE -- '^[[:space:]]+--- PASS: Test[^/]+/' "$LOG" | xargs -I{} echo "PASS: {}"
grep -cE -- '^[[:space:]]+--- FAIL: Test[^/]+/' "$LOG" | xargs -I{} echo "FAIL: {}"
exit "$status"
