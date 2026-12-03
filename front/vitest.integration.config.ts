import { defineConfig } from 'vitest/config';

/**
 * Pruebas de integración S6 (front ↔ gateway) y flujos de negocio.
 *   npm run test:integration
 * El globalSetup crea un entorno efímero con Testcontainers (docker-compose.yml
 * del repo, puertos aleatorios) y lo destruye al terminar.
 */
export default defineConfig({
  test: {
    include: ['integration/**/*.int.test.ts'],
    environment: 'jsdom',
    globalSetup: ['integration/setup/global.ts'],
    setupFiles: ['integration/setup/env.ts'],
    // Un solo archivo a la vez: comparten el mismo entorno y los mismos usuarios demo.
    fileParallelism: false,
    testTimeout: 60_000,
    hookTimeout: 900_000,
    reporters: ['verbose'],
    env: { TZ: 'America/Bogota' },
  },
});
