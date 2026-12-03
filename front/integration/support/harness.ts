/**
 * Utilidades de las pruebas de integración.
 *
 * - `tap()`: espía el conector. Envuelve fetch (el único camino del front al
 *   gateway) y guarda cada intercambio: método, URL, cabeceras y cuerpo enviados,
 *   estado y cuerpo recibidos. Los oráculos miran aquí lo que de verdad cruzó
 *   el conector, no solo lo que devolvió la función del front.
 * - `signInAs()`: inicia sesión por el camino real del front (login() + createSession()).
 */
import { vi } from 'vitest';
import { login } from '../../src/features/auth/api/authApi';
import { createSession } from '../../src/features/auth/components/AuthIntegration';
import { setApiSession, type Session } from '../../src/shared/api/client';

export const DEMO_PASSWORD = 'Demo-Pass-2026!';
export const ANA = 'ana.garcia@demo.test'; // residente, A-101, Los Pinos
export const LUIS = 'luis.mora@demo.test'; // guardia, Los Pinos
export const LOS_PINOS = '00000000-0000-0000-0000-000000000001';
export const ALTO_DEL_BOSQUE = '00000000-0000-0000-0000-000000000002';

export interface Exchange {
  method: string;
  url: string;
  path: string;
  requestHeaders: Record<string, string>;
  requestBody: unknown;
  status: number;
  responseBody: unknown;
}

export function tap() {
  const exchanges: Exchange[] = [];
  const realFetch = globalThis.fetch;
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const res = await realFetch(input, init);
    const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url;
    const headers: Record<string, string> = {};
    new Headers(init?.headers).forEach((v, k) => { headers[k] = v; });
    const text = await res.clone().text();
    let body: unknown = text;
    try { body = text ? JSON.parse(text) : null; } catch { /* no JSON */ }
    let reqBody: unknown = init?.body ?? null;
    try { reqBody = typeof init?.body === 'string' ? JSON.parse(init.body) : reqBody; } catch { /* no JSON */ }
    exchanges.push({
      method: init?.method ?? 'GET', url, path: new URL(url).pathname,
      requestHeaders: headers, requestBody: reqBody, status: res.status, responseBody: body,
    });
    return res;
  });
  return {
    exchanges,
    last: (pathPart: string) => [...exchanges].reverse().find((e) => e.path.includes(pathPart)),
  };
}

export async function signInAs(email: string): Promise<Session> {
  const identity = await login(email, DEMO_PASSWORD, false);
  const complex = identity.complexes[0];
  if (!complex) throw new Error(`${email} no tiene conjuntos`);
  const session = createSession(identity, complex);
  setApiSession(session);
  return session;
}

/** Ventana de vigencia en el formato que arma el formulario del front (día + hora locales). */
export function windowFromNow(startMin: number, endMin: number) {
  const pad = (n: number) => String(n).padStart(2, '0');
  const parts = (d: Date) => ({ day: `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`, time: `${pad(d.getHours())}:${pad(d.getMinutes())}` });
  const now = Date.now();
  return { from: parts(new Date(now + startMin * 60_000)), until: parts(new Date(now + endMin * 60_000)) };
}

export const unique = (label: string) => `${label} ${Math.random().toString(36).slice(2, 8)}`;
