/**
 * Fixtures comunes de las pruebas de sistema.
 * - `available` (automático): si el criterio de entrada falló, la prueba se
 *   salta con la anotación NO CONCLUYENTE en vez de fallar.
 * - `actor(email, conjunto?)`: abre un navegador aparte (otra persona u otro
 *   dispositivo), inicia sesión por la UI y devuelve su página.
 */
/* eslint-disable no-empty-pattern, react-hooks/rules-of-hooks -- sintaxis de fixtures de Playwright: `({}, use)` no es un hook de React */
import { test as base, expect, type Page } from '@playwright/test';
import { LoginPage } from '../pages/LoginPage';

export const DEMO_PASSWORD = 'Demo-Pass-2026!';
export const USERS = {
  pedro: 'pedro.gomez@demo.test', // residente B-201, Alto del Bosque
  marta: 'marta.ruiz@demo.test', // guardia, Alto del Bosque
  andres: 'andres.vega@demo.test', // residente en Los Pinos (A-102) y guardia en Alto del Bosque
  sofia: 'sofia.diaz@demo.test', // residente en Los Pinos (A-102) y en Alto del Bosque
  luis: 'luis.mora@demo.test', // guardia, Los Pinos
} as const;
export const ALTO_DEL_BOSQUE = 'Alto del Bosque';
export const LOS_PINOS = 'Los Pinos';

type Fixtures = {
  available: void;
  actor: (email: string, complexName?: string) => Promise<Page>;
};

export const test = base.extend<Fixtures>({
  available: [async ({}, use, testInfo) => {
    if (process.env.SYSTEM_AVAILABLE !== '1') {
      testInfo.annotations.push({ type: 'verdict', description: 'NO CONCLUYENTE' });
      test.skip(true, `NO CONCLUYENTE: el sistema no está disponible (${process.env.SYSTEM_UNAVAILABLE_REASON})`);
    }
    await use();
  }, { auto: true }],

  actor: async ({ browser }, use) => {
    const contexts: Awaited<ReturnType<typeof browser.newContext>>[] = [];
    await use(async (email, complexName) => {
      const ctx = await browser.newContext();
      contexts.push(ctx);
      const page = await ctx.newPage();
      await new LoginPage(page).signIn(email, DEMO_PASSWORD, complexName);
      return page;
    });
    await Promise.all(contexts.map((c) => c.close()));
  },
});

export { expect };

/** Nombre y documento únicos por prueba: ninguna depende de datos de otra. */
export const uniqueName = (label: string) => `${label} ${Date.now().toString(36)}${Math.random().toString(36).slice(2, 5)}`;
export const uniqueDocument = () => `${Date.now()}`.slice(-10);
