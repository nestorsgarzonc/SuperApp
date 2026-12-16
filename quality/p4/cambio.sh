#!/usr/bin/env bash
# QA-4 y QA-5 · Prueba de un cambio (escenarios de tiempo de diseño, basados en cambios).
#
#   bash quality/p4/cambio.sh quality/p4/cambios/qa5-mensajero.patch
#   DEPLOY=1 bash quality/p4/cambio.sh <patch>    # además lo despliega y lo deja corriendo
#
# Aplica el cambio en un worktree temporal sobre HEAD y mide:
#   · elementos modificados: archivos, líneas, y cuáles son código del gateway
#   · componentes desplegables que hay que reconstruir
#   · pruebas afectadas: corre las suites de cada componente tocado ANTES de
#     ajustar pruebas (las que fallan son las afectadas)
# El esfuerzo humano se registra aparte (documento, sección 5).
#
# BASE=HEAD (por omisión) aplica el cambio sobre el último commit; BASE=worktree
# lo aplica sobre el árbol de trabajo actual (p. ej. con las tácticas aún sin
# commit), tomando una instantánea que no toca la rama ni el índice.
source "$(dirname "$0")/lib.sh"

PATCH="$(cd "$(dirname "$1")" && pwd)/$(basename "$1")"
NAME="$(basename "$PATCH" .patch)"
WT="$(mktemp -d)/wt"
BASE_REF=HEAD
if [ "${BASE:-HEAD}" = worktree ]; then
  idx="$(mktemp)"
  GIT_INDEX_FILE="$idx" git -C "$ROOT" read-tree HEAD
  GIT_INDEX_FILE="$idx" git -C "$ROOT" add -A
  BASE_REF=$(git -C "$ROOT" commit-tree "$(GIT_INDEX_FILE="$idx" git -C "$ROOT" write-tree)" -p HEAD -m "p4: instantánea del árbol de trabajo")
  rm -f "$idx"
fi
git -C "$ROOT" worktree add -q --detach "$WT" "$BASE_REF"
trap 'git -C "$ROOT" worktree remove --force "$WT" >/dev/null 2>&1 || true' EXIT
git -C "$WT" apply "$PATCH"
git -C "$WT" add -A
OUT="$RESULTS/$NAME-medidas.txt"
{
  echo "cambio: $NAME (sobre $(git -C "$ROOT" rev-parse --short HEAD)$([ "$BASE_REF" = HEAD ] || echo " + árbol de trabajo"))"
  echo "--- elementos modificados"
  git -C "$WT" diff --cached --stat | tail -n +1
  files=$(git -C "$WT" diff --cached --name-only)
  echo "archivos: $(echo "$files" | wc -l | tr -d ' ')"
  gw=$(echo "$files" | grep -c '^back/api-gateway/.*\.go$' || true)
  gwtest=$(echo "$files" | grep -c '^back/api-gateway/.*_test\.go$' || true)
  echo "archivos Go del gateway: $gw ($((gw - gwtest)) de código, $gwtest de pruebas)"
  echo "--- componentes que se reconstruyen"
  echo "$files" | awk -F/ '
    /routes\.json$/                   { print "tabla de rutas (configuración, montada en el gateway)"; next }
    /^back\/api-gateway\//            { print "api-gateway (imagen)" }
    /^back\/control-de-accesos\/ms\// { print "control-de-accesos (imagen)" }
    /^back\/control-de-accesos\/db\// { print "control-de-accesos-migrate (migración)" }
    /^back\/notificaciones\/ms\//     { print "notificaciones (imagen)" }
    /^back\/auth\//                   { print "auth (imagen)" }
    /^front\//                        { print "front (imagen)" }
    /^docker-compose\.yml$/           { print "docker-compose.yml (configuración)" }
' | sort -u
  echo "--- pruebas de los componentes tocados"
  if echo "$files" | grep -v 'routes\.json$' | grep -q '^back/api-gateway/'; then
    (cd "$WT/back/api-gateway" && go test ./... 2>&1 | grep -E '^(ok|FAIL|--- FAIL)' ) || true
  fi
  if echo "$files" | grep -q '^back/control-de-accesos/'; then
    (cd "$WT/back/control-de-accesos/ms" && go test ./... 2>&1 | grep -E '^(ok|FAIL|--- FAIL)' ) || true
  fi
  if echo "$files" | grep -q '^front/'; then
    ln -s "$ROOT/front/node_modules" "$WT/front/node_modules"
    (cd "$WT/front" && npx tsc -b --noEmit 2>&1 | tail -5; npx vitest run 2>&1 | grep -E 'Test Files|Tests  |FAIL' ) || true
    rm "$WT/front/node_modules"
  fi
} | tee "$OUT"

if [ -n "${DEPLOY:-}" ]; then
  services=$(git -C "$WT" diff --cached --name-only | awk -F/ '
    /routes\.json$/                   { next }
    /^back\/api-gateway\//            { print "api-gateway" }
    /^back\/control-de-accesos\/ms\// { print "control-de-accesos" }
    /^back\/control-de-accesos\/db\// { print "control-de-accesos-migrate" }
    /^front\//                        { print "front" }' | sort -u | tr '\n' ' ')
  extra="${EXTRA_SERVICES:-}"
  build=--build
  [ -n "$services" ] || build=""   # cambio solo de configuración: no se compila nada
  start=$(python3 -c 'import time;print(time.time())')
  docker compose -p superapp --project-directory "$WT" -f "$WT/docker-compose.yml" up -d $build $services $extra 2>&1 | tail -1
  wait_healthy
  python3 -c "import time;print('despliegue del cambio: %.1f s (servicios: $services$extra; ${build:-sin compilar})' % (time.time()-$start))" | tee -a "$OUT"
fi
