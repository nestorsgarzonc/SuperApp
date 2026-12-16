# Verificación no funcional a nivel de sistema (entrega 4)

Seis escenarios de atributos de calidad contra el sistema desplegado. El
documento del equipo (team-D-p4) explica cada escenario, su umbral y su
análisis; aquí está cómo correrlos.

| ID | Atributo | Tipo | Enfoque | Comando |
|---|---|---|---|---|
| QA-1 | Rendimiento | ejecución | carga (y búsqueda del límite con `RATE`) | `bash quality/p4/qa1-rendimiento.sh` |
| QA-2 | Disponibilidad | ejecución | inyección de fallas (notificaciones congelado 30 s) | `bash quality/p4/qa2-disponibilidad.sh` |
| QA-3 | Seguridad | ejecución | explotación de debilidades (fuerza bruta) + ZAP baseline | `bash quality/p4/qa3-seguridad.sh` |
| QA-4 | Integrabilidad | diseño | basado en cambios: integrar un microservicio nuevo | `bash quality/p4/cambio.sh quality/p4/cambios/qa4-*.patch` |
| QA-5 | Modificabilidad | diseño | basado en cambios: un tipo de visitante nuevo | `bash quality/p4/cambio.sh quality/p4/cambios/qa5-*.patch` |
| QA-6 | Desplegabilidad | diseño | basado en cambios: versión nueva de un servicio en uso | `bash quality/p4/qa6-despliegue.sh` |

Todo junto, con la evidencia en `quality/p4/results/<fase>/`:

```sh
docker compose up -d --build              # despliegue, un solo comando
FASE=antes bash quality/p4/run-all.sh     # ~35 min
```

Requisitos: Docker (k6, ZAP y whoami corren en contenedores), Node 20+, Go,
Python 3 y las dependencias del front (`cd front && npm ci`) para QA-5.

## Validez de las mediciones

- **Reset antes de cada repetición** (`reset_data` en `lib.sh`): borra los
  pases, registros y avisos `P4-*` de corridas anteriores y vacía Redis
  (contadores de rate limit y sesiones revocadas). Los datos demo no cambian.
- **Calentamiento** de 30 s (QA-1) o 15 s (QA-2) a media carga, fuera del veredicto.
- **Tres repeticiones** de cada escenario medido (QA-1, QA-2, QA-3, QA-6).
- **Entorno**: cada corrida guarda `*-entorno.txt` (máquina, Docker, commit, límites).
- k6 corre dentro de la red `superapp_default` y llega al gateway por su
  nombre, sin pasar por el reenvío de puertos de Docker Desktop.

## Cambios de prueba (QA-4, QA-5)

`cambio.sh` aplica un parche en un worktree temporal sobre `HEAD`, cuenta
archivos y líneas, lista los componentes que hay que reconstruir y corre las
pruebas de cada componente tocado. Con `DEPLOY=1` además lo despliega.

- `cambios/qa4-antes-paqueteria.patch`: integrar `paqueteria` con las rutas en código.
- `cambios/qa4-despues-reservas.patch`: integrar `reservas` con `routes.json` (táctica T2).
- `cambios/qa5-mensajero.patch`: agregar el tipo de visitante MESSENGER.
