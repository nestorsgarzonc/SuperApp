# Pruebas de integración · S2 (gateway ↔ control-de-accesos) y K6/K7 (gateway ↔ auth)

Sub-estructuras de la Entrega 2 de Software Quality (Felipe). Código en
`back/api-gateway/integration/` (build tag `integration`); contrato K2 en
`contracts/gateway-ca-role.json`.

## Cómo correrlas

```sh
bash scripts/test-integration-gateway.sh        # construye imágenes, crea el entorno, corre y destruye
bash scripts/inject-defects-s2.sh             # inyecta DF-K67-1, DF-K67-2 y DF-S2-1 y lista quién los detecta
```

Requisitos: Docker y Go 1.24+. La primera corrida agrega testcontainers-go al
`go.mod` del gateway (`go get` + `go mod tidy`) y construye las imágenes.

## Entorno efímero

`TestMain` (Testcontainers) crea una red propia con Postgres 18, Redis 8,
auth (esquema y usuarios demo con su init), control-de-accesos (migraciones y
seeds) y Toxiproxy, todos en puertos libres. La llave RS256 de auth se genera
en cada corrida. El gateway corre en el proceso de la prueba con sus clientes
reales (JWKS, membresías, revocación en Redis), así cada caso puede variar su
configuración (secretos, tiempo de espera) y empieza con cachés vacías.

```
gateway → tap (registra lo que cruza) → Toxiproxy (fallas) → auth | control-de-accesos | Redis
```

En K6/K7, control-de-accesos queda fuera de la sub-estructura y lo sustituye un
stub que también registra. En S2, auth es real y solo se usa para obtener tokens.

**Aislamiento:** base de datos nueva en cada corrida; cada caso arma su propio
gateway; los usuarios demo solo se leen; cada falla inyectada (proxy cerrado,
latencia) se retira al terminar el caso.

## Oráculos

Del otro lado del conector, no solo la respuesta del gateway: lo que recibieron
auth y control-de-accesos (tap: método, path, cabeceras y estado), la marca
`auth:revoked:sid:<sid>` en Redis, las sesiones en `auth_sessions` y el registro
del gateway.

## Casos

| ID | Qué verifica |
|---|---|
| K67-01 | El gateway carga el JWKS real; el kid de los tokens está publicado |
| K67-02 | Login por el gateway crea la sesión en `auth_sessions` |
| K67-03 | Una ruta pública llega a auth sin cabeceras de identidad del cliente |
| K67-04 | Un token de auth cruza con `X-User-ID` = `sub` y `Authorization` intacto |
| K67-05 | Token firmado con otra llave → 401 y auth no recibe la petición |
| K67-06 | El contexto del conjunto llega firmado (HMAC) y auth lo acepta |
| K67-07a/b | Firma de hace 59 s → 200; de hace 61 s → 403 |
| K67-08 | Logout → marca en Redis (TTL ≤ 16 min) → 401 sin llegar a auth |
| K67-09 | Redis inalcanzable → el token revocado se acepta (falla abierta documentada) |
| K67-10 | auth caído → tokens válidos con llaves en caché; login → 503 |
| S2-01 | Ruta de CA con `X-Gateway-Secret` y `X-User-ID` |
| S2-02 | Con conjunto: consulta del rol con `X-Internal-Secret` y reenvío con `X-Complex-Role` |
| S2-03 | Rol y usuario falsos del cliente se reemplazan |
| S2-04 | Conjunto ajeno → 403 `PERM_003`, CA no recibe la petición |
| S2-05 | Secreto interno incorrecto → 503, nunca 403 |
| S2-06 | El rol se consulta una vez y luego sale de la caché |
| S2-07c/p | Contrato K2: consumidor (resolver del gateway contra el stub del contrato) y proveedor (CA real) |
| S2-08 | CA lento en la consulta del rol → 503 a los 3 s |
| S2-09 | CA lento en el reenvío → 504 al vencer el tiempo |
| S2-10 | Conexión con CA caída → 503 |
| S2-11 | `X-Gateway-Secret` incorrecto → 401 de CA, devuelto tal cual |
