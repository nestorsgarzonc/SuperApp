#!/usr/bin/env bash
# S4 (control-de-accesos ↔ notificaciones, conector K4): un solo comando.
# Compila los binarios reales de control-de-accesos (con -tags dev, como en
# docker-compose), de notificaciones y de Toxiproxy; crea el entorno efímero con
# Testcontainers (Postgres 18, los dos servicios y Toxiproxy en puertos
# libres), corre las pruebas, imprime el veredicto de cada una con su ID y
# destruye el entorno.
#
#   bash scripts/test-integration-ca-notif.sh                 # toda la suite
#   bash scripts/test-integration-ca-notif.sh -run 'TestS4/S4-07'
#
# Requisitos: Docker y Go 1.26+. Variables opcionales: IT_POSTGRES_IMAGE,
# IT_RUNTIME_IMAGE (imagen Linux donde corren los binarios estáticos).
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
CA="$ROOT/back/control-de-accesos/ms"
NOTIF="$ROOT/back/notificaciones/ms"
BIN=${IT_BIN_DIR:-$(mktemp -d)}
LOG=$(mktemp)
trap 'rm -f "$LOG"; [ -z "${IT_BIN_DIR:-}" ] && rm -rf "$BIN"' EXIT

echo "[integration] compilando control-de-accesos, notificaciones y toxiproxy"
(cd "$CA" && CGO_ENABLED=0 GOOS=linux GOARCH=${IT_GOARCH:-$(go env GOARCH)} go build -tags dev -o "$BIN/ca" ./cmd/api)
(cd "$NOTIF" && CGO_ENABLED=0 GOOS=linux GOARCH=${IT_GOARCH:-$(go env GOARCH)} go build -o "$BIN/notif" ./cmd/server)
if [ ! -x "$BIN/toxiproxy" ]; then
	(cd "$CA" && CGO_ENABLED=0 GOOS=linux GOARCH=${IT_GOARCH:-$(go env GOARCH)} go install github.com/Shopify/toxiproxy/v2/cmd/server@v2.12.0 && T="$(go env GOPATH)/bin"; [ -x "$T/server" ] && mv "$T/server" "$BIN/toxiproxy" || mv "$T/linux_${IT_GOARCH:-$(go env GOARCH)}/server" "$BIN/toxiproxy")
fi
export IT_CA_BIN="$BIN/ca" IT_NOTIF_BIN="$BIN/notif" IT_TOXIPROXY_BIN="$BIN/toxiproxy"

cd "$CA"
echo "[integration] corriendo S4"
set +e
go test -tags=integration -count=1 -p 1 -timeout 15m -v "$@" ./integration/ 2>&1 | tee "$LOG"
status=${PIPESTATUS[0]}
set -e

echo
echo "Veredicto por prueba"
grep -E -- '^[[:space:]]+--- (PASS|FAIL|SKIP): Test[^/]+/S4-[^/ ]+ ' "$LOG" | sed -E 's/^[[:space:]]+--- (PASS|FAIL|SKIP): Test[^/]+\/([^ ]+) \(([0-9.]+s)\)/\1  \2  (\3)/' | sed -E 's/_/ /g'
echo
echo "PASS: $(grep -cE -- '^[[:space:]]+--- PASS: Test[^/]+/S4-[^/ ]+ ' "$LOG")"
echo "FAIL: $(grep -cE -- '^[[:space:]]+--- FAIL: Test[^/]+/S4-[^/ ]+ ' "$LOG")"
exit "$status"
