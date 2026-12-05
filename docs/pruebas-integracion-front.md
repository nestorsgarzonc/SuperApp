# Pruebas de integración · S3 (front ↔ gateway) y flujos de negocio

Sub-estructura **S3**: el código del front que habla con el backend
(`authApi.login/logout`, `lib/http`, `shared/api/client`, `accessApi`) y el
**API gateway** real, por el conector K3 (HTTP `/api/v1`, JSON). Detrás del
gateway corren auth, control-de-accesos, notificaciones, Postgres y Redis
reales. Los flujos FL-01 y FL-02 cruzan front → gateway → auth y
control-de-accesos.

## Cómo correrlas

```sh
cd front && npm run test:integration      # crea el entorno, corre y destruye (≈1–5 min)
bash scripts/inject-defects-s3.sh         # inyecta DF-S3-1 y DF-S3-2 y lista quién los detecta
```

Requisitos: Docker y Node 20+. La primera corrida construye las imágenes.

## Entorno efímero

`integration/setup/global.ts` usa Testcontainers (`DockerComposeEnvironment`)
sobre el `docker-compose.yml` del repo:

- nombre de proyecto aleatorio → volúmenes y base de datos nuevos en cada corrida;
- puertos publicados en `0` → el sistema operativo asigna uno libre; la URL del
  gateway llega a las pruebas con `inject('gatewayUrl')`;
- al terminar, `down({ removeVolumes: true })`.

Aislamiento entre pruebas: antes de cada una se borran la sesión y los tokens
del front; cada prueba crea sus propios pases con un nombre único; los usuarios
demo solo se leen.

## Oráculos

- **En el conector:** `tap()` envuelve `fetch` (el único camino del front al
  gateway) y guarda método, URL, cabeceras y cuerpos enviados y recibidos.
- **Contrato del consumidor:** `integration/support/contract.ts` (zod) describe
  lo que el front necesita de cada respuesta; las respuestas reales se validan
  contra esos esquemas.
- **Del otro lado:** el estado del pase se vuelve a leer por la API (USED,
  CANCELLED, ACTIVE) después de la acción.

## Casos

| ID | Qué verifica |
|---|---|
| S3-01 | Conectividad: `/healthz` y 404 `RES_001` del propio gateway |
| S3-02 | `login()`: `{user, tokens}` y membresías cumplen el contrato; el correo viaja normalizado |
| S3-03 | Credenciales inválidas → 401, sin tokens |
| S3-04 | Ruta protegida sin token → 401 `AUTH_001` |
| S3-05 | Token de una sesión cerrada → 401 y el front limpia la sesión |
| S3-06 | Cada petición lleva `Bearer` y `X-Complex-ID` |
| S3-07a/b | Conjunto ajeno → 403 `PERM_003`; `X-Complex-ID` mal formado → 422 `VAL_004` |
| S3-08 | Crear pase: 201, `AccessGrant` válido, fechas sin cambiar de instante |
| S3-09 | Hora local de Bogotá → mismo instante UTC |
| S3-10a/b | `visitor_name` 200 → 201; 201 → 422 con `details.visitor_name` |
| S3-10c | Defecto conocido: 101 "ñ" (202 bytes) se rechaza aunque el front lo permite |
| S3-11a/b | `valid_until` pasado o igual a `valid_from` → 422 |
| S3-12 | Cuerpo > 1 MiB → 413 `SYS_003` del gateway |
| FL-01 | Residente crea QR → guardia lo valida → el pase queda USED |
| FL-02a–d | Segundo escaneo (ALREADY_USED), pase revocado (CANCELLED), residente sin permiso (403), código inexistente (NOT_FOUND) |
