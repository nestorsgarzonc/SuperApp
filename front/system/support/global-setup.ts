/**
 * Criterio de entrada: antes de correr se comprueba que el sistema desplegado
 * esté listo para dar un veredicto. Dos condiciones, ambas por el borde:
 *
 *   1. Disponible: la página responde y un login con credenciales inválidas
 *      recibe 401 (prueba que front → gateway → auth están arriba).
 *   2. Datos listos: cada usuario demo que usan las pruebas inicia sesión con
 *      200 (prueba que el despliegue cargó los datos, WITH_DEMO_DATA=1).
 *
 * Si alguna falla, todas las pruebas se reportan NO CONCLUYENTES: no se puede
 * decir que pasan ni que fallan. El resultado viaja a los workers por
 * variables de entorno.
 */
import type { FullConfig } from '@playwright/test';
import { DEMO_PASSWORD, USERS } from './demo-data';

const login = (base: string, email: string, password: string) =>
  fetch(`${base}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ email, password }),
    signal: AbortSignal.timeout(5000),
  });

async function checkAvailable(base: string): Promise<string> {
  const page = await fetch(base, { signal: AbortSignal.timeout(5000) });
  if (!page.ok) return `la UI respondió ${page.status}`;
  // Credenciales inválidas a propósito: 401 prueba que front → gateway → auth están arriba.
  const res = await login(base, 'no-existe@demo.test', 'x');
  if (res.status !== 401) return `el login respondió ${res.status} en vez de 401`;
  return '';
}

async function checkDemoData(base: string): Promise<string> {
  for (const [name, email] of Object.entries(USERS)) {
    const res = await login(base, email, DEMO_PASSWORD);
    if (res.status === 429) return `el gateway limitó los inicios de sesión (429); desplegar con RATE_LIMIT_PUBLIC_PER_MIN más alto`;
    if (res.status !== 200) return `faltan los datos demo: el login de ${name} (${email}) respondió ${res.status} en vez de 200`;
  }
  return '';
}

export default async function globalSetup(config: FullConfig) {
  const base = config.projects[0]?.use.baseURL ?? 'http://localhost:3000';
  let reason = '';
  try {
    reason = (await checkAvailable(base)) || (await checkDemoData(base));
  } catch (e) {
    reason = `no se pudo conectar con ${base} (${(e as Error).message})`;
  }
  process.env.SYSTEM_AVAILABLE = reason ? '0' : '1';
  process.env.SYSTEM_UNAVAILABLE_REASON = reason;
  console.log(
    reason
      ? `[sistema] NO LISTO: ${reason} → pruebas NO CONCLUYENTES`
      : `[sistema] disponible en ${base}, con los ${Object.keys(USERS).length} usuarios demo`,
  );
}
