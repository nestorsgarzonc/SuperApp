import { defineConfig } from '@playwright/test';

/**
 * Pruebas funcionales de sistema (entrega 3): el sistema desplegado con
 * `docker compose up -d --build`, como caja negra, por la interfaz de usuario.
 *
 *   npm run test:system                 # contra http://localhost:3000
 *   APP_URL=https://... npm run test:system
 *
 * Si el sistema no responde, cada prueba sale NO CONCLUYENTE (no FALLA).
 * Al final se imprime y se guarda la matriz de trazabilidad
 * (system/report/trazabilidad.md).
 */
export default defineConfig({
  testDir: 'system/tests',
  globalSetup: './system/support/global-setup.ts',
  // Las pruebas usan los mismos usuarios demo: una a la vez.
  workers: 1,
  fullyParallel: false,
  retries: 0,
  timeout: 120_000,
  expect: { timeout: 15_000 },
  reporter: [['list'], ['./system/support/traceability-reporter.ts']],
  use: {
    baseURL: process.env.APP_URL ?? 'http://localhost:3000',
    channel: process.env.E2E_CHANNEL ?? 'chrome',
    headless: process.env.HEADED ? false : true,
    timezoneId: 'America/Bogota',
    locale: 'es-CO',
    serviceWorkers: 'block',
    screenshot: 'only-on-failure',
    trace: 'retain-on-failure',
  },
});
