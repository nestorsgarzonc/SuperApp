import { afterEach, beforeEach, inject, vi } from 'vitest';

// El cliente del front lee VITE_API_BASE_URL al cargarse: se apunta al gateway efímero
// antes de que cada archivo de pruebas importe sus módulos.
vi.stubEnv('VITE_API_BASE_URL', `${inject('gatewayUrl')}/api/v1`);

// Aislamiento entre pruebas: cada una empieza sin sesión ni tokens en el front.
beforeEach(async () => {
  const { setApiSession } = await import('../../src/shared/api/client');
  const { setAccessToken, setRefreshToken } = await import('../../src/lib/http');
  setApiSession(null);
  setAccessToken(null);
  setRefreshToken(null);
});

afterEach(() => {
  vi.restoreAllMocks();
});
