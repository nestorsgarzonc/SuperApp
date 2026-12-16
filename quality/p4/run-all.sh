#!/usr/bin/env bash
# Corre los seis escenarios contra el sistema desplegado y guarda la evidencia
# en quality/p4/results/<FASE>/ (FASE=antes|despues).
#   docker compose up -d --build        # despliegue, un solo comando
#   FASE=antes bash quality/p4/run-all.sh
set -uo pipefail
P4="$(cd "$(dirname "$0")" && pwd)"
export RESULTS="$P4/results/${FASE:-antes}"
mkdir -p "$RESULTS"
run() { echo; echo "════ $1 ════"; shift; "$@"; }
{
  run "QA-1 rendimiento"        bash "$P4/qa1-rendimiento.sh"
  run "QA-2 disponibilidad"     bash "$P4/qa2-disponibilidad.sh"
  run "QA-3 seguridad"          bash "$P4/qa3-seguridad.sh"
  run "QA-4 integrabilidad"     env BASE="${QA4_BASE:-HEAD}" bash "$P4/cambio.sh" "${QA4_PATCH:-$P4/cambios/qa4-antes-paqueteria.patch}"
  run "QA-5 modificabilidad"    env BASE="${QA4_BASE:-HEAD}" bash "$P4/cambio.sh" "${QA5_PATCH:-$P4/cambios/qa5-mensajero.patch}"
  run "QA-6 desplegabilidad"    bash "$P4/qa6-despliegue.sh"
} 2>&1 | tee "$RESULTS/run-all.log"
