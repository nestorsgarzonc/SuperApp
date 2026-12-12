/**
 * Fixtures comunes de las pruebas de sistema.
 * - `available` (automático): si el criterio de entrada falló (sistema no
 *   disponible o sin datos demo), la prueba se salta con la anotación
 *   NO CONCLUYENTE en vez de fallar.
 * - `actor(email, conjunto?)`: abre un navegador aparte (otra persona u otro
 *   dispositivo), inicia sesión por la UI y devuelve su página.
 */
/* eslint-disable no-empty-pattern, react-hooks/rules-of-hooks -- sintaxis de fixtures de Playwright: `({}, use)` no es un hook de React */
import { test as base, expect, type Page } from '@playwright/test';
import { LoginPage } from '../pages/LoginPage';
import { DEMO_PASSWORD } from './demo-data';

export { ALTO_DEL_BOSQUE, DEMO_PASSWORD, LOS_PINOS, USERS } from './demo-data';

type Fixtures = {
  available: void;
  actor: (email: string, complexName?: string) => Promise<Page>;
};

export const test = base.extend<Fixtures>({
  available: [async ({}, use, testInfo) => {
    if (process.env.SYSTEM_AVAILABLE !== '1') {
      testInfo.annotations.push({ type: 'verdict', description: 'NO CONCLUYENTE' });
      test.skip(true, `NO CONCLUYENTE: no se cumple el criterio de entrada (${process.env.SYSTEM_UNAVAILABLE_REASON})`);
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
