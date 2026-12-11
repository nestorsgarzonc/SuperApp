/**
 * Criterio de entrada: antes de correr se comprueba que el sistema desplegado
 * responda en su borde (la página y el login a través del gateway). Si no,
 * todas las pruebas se reportan NO CONCLUYENTES: no se puede decir que pasan ni
 * que fallan. El resultado viaja a los workers por variables de entorno.
 */
import type { FullConfig } from '@playwright/test';

export default async function globalSetup(config: FullConfig) {
  const base = config.projects[0]?.use.baseURL ?? 'http://localhost:3000';
  let reason = '';
  try {
    const page = await fetch(base, { signal: AbortSignal.timeout(5000) });
    if (!page.ok) reason = `la UI respondió ${page.status}`;
    // Credenciales inválidas a propósito: 401 prueba que front → gateway → auth están arriba.
    const login = await fetch(`${base}/api/v1/auth/login`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ email: 'no-existe@demo.test', password: 'x' }),
      signal: AbortSignal.timeout(5000),
    });
    if (!reason && login.status !== 401) reason = `el login respondió ${login.status} en vez de 401`;
  } catch (e) {
    reason = `no se pudo conectar con ${base} (${(e as Error).message})`;
  }
  process.env.SYSTEM_AVAILABLE = reason ? '0' : '1';
  process.env.SYSTEM_UNAVAILABLE_REASON = reason;
  console.log(reason ? `[sistema] NO DISPONIBLE: ${reason} → pruebas NO CONCLUYENTES` : `[sistema] disponible en ${base}`);
}
