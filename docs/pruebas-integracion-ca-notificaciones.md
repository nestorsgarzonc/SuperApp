# Pruebas de integración S4: control-de-accesos ↔ notificaciones (K4)

Sub-estructura: control-de-accesos (CA) + notificaciones, unidas por el conector
K4 (`POST /internal/notifications` con `X-Internal-Secret`, contrato en
[`events.md`](events.md) y [`contracts/ca-notificaciones.json`](../contracts/ca-notificaciones.json)).
Las dos partes y sus bases de datos son reales; el gateway queda fuera y la
prueba hace de driver con las cabeceras de confianza.

```bash
bash scripts/test-integration-ca-notif.sh     # crea el entorno, corre S4 y lo destruye
bash scripts/inject-defects-s4.sh             # adecuación: DF-S4-1..4
```

Requisitos: Docker y Go 1.26+. El script compila los binarios de CA (`-tags dev`),
notificaciones y Toxiproxy, y Testcontainers los corre en contenedores con
Postgres 18 en una red propia y puertos libres. Variables opcionales:
`IT_POSTGRES_IMAGE`, `IT_RUNTIME_IMAGE`, `IT_BIN_DIR` (reusar binarios).

| ID | Aspecto | Qué verifica |
|---|---|---|
| S4-01 | Conectividad | Un pase creado en CA llega a la bandeja de notificaciones con `source = control-de-accesos` |
| S4-02 | Interfaz y datos | Campos del evento `grant_created`, exclusión del actor, UTF-8 y `event_id` UUID v7 |
| S4-03 | Interfaz | Validación en portería: `VISITOR` para los dos residentes, un solo evento |
| S4-04a/b | Valores límite | `title` 200/201 (recorte) y `user_ids` 5000/5001 (202/422) |
| S4-05c/p | Contrato por ambos lados | Consumidor: notifier real contra stub del contrato. Proveedor: notificaciones real, N1–N4 |
| S4-06 | Falla: parte caída | CA responde 201 sin bloquearse, 3 intentos y el aviso se pierde |
| S4-07 | Falla: parte que no responde | Latencia de 4 s: 3 intentos por timeout con el mismo `event_id`, un solo aviso |
| S4-08 | Falla: 5xx | Notificaciones sin BD responde 500; el reintento entrega el aviso una vez |
| S4-09 | Error | `X-Internal-Secret` incorrecto: 401, un solo intento, el pase se crea |
| S4-10 | Interfaz (caso negativo) | Un QR inexistente en portería no envía ningún aviso |
