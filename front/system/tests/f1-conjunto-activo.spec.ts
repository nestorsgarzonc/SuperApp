/**
 * F1 · Elegir el conjunto activo (membresías y rol).
 *
 * Caja negra por la UI del sistema desplegado. El veredicto se lee en pantalla:
 * qué conjuntos ofrece la pantalla de selección, qué muestran el chip y el menú
 * después de elegir, y cómo responde la portería a un pase de otro conjunto.
 * Datos demo: Andrés (residente en Los Pinos, guardia en Alto del Bosque),
 * Sofía (residente en ambos), Pedro (solo Alto del Bosque), Marta (guardia, Alto
 * del Bosque), Luis (guardia, Los Pinos). Cada prueba crea sus propios pases.
 */
import { ALTO_DEL_BOSQUE, DEMO_PASSWORD, LOS_PINOS, USERS, expect, test, uniqueName } from '../support/fixtures';
import { ComplexPage } from '../pages/ComplexPages';
import { GatePage } from '../pages/GatePage';
import { ResidentPages } from '../pages/ResidentPages';

const NOT_VALIDATED = 'No se pudo validar el pase. Verifica el código o valídalo por documento.';

test.describe('F1 · Elegir el conjunto activo', () => {
  test('F1-01 una persona con dos membresías (Andrés) ve la pantalla de selección con sus dos conjuntos y ninguno más', { tag: ['@FR-1.1'] }, async ({ page }) => {
    const c = new ComplexPage(page);
    await c.startLogin(USERS.andres, DEMO_PASSWORD);
    await expect(c.heading).toBeVisible();
    await expect(c.options).toHaveCount(2);
    await expect(c.options.filter({ hasText: LOS_PINOS })).toHaveCount(1);
    await expect(c.options.filter({ hasText: ALTO_DEL_BOSQUE })).toHaveCount(1);
  });

  test('F1-02 Sofía (residente en los dos conjuntos) también ve los dos y puede entrar a cualquiera', { tag: ['@FR-1.1'] }, async ({ page }) => {
    const c = new ComplexPage(page);
    await c.startLogin(USERS.sofia, DEMO_PASSWORD);
    await expect(c.options).toHaveCount(2);
    await c.choose(ALTO_DEL_BOSQUE);
    expect(await c.activeComplex()).toContain(ALTO_DEL_BOSQUE);
  });

  for (const [name, email, complex] of [
    ['Pedro', USERS.pedro, ALTO_DEL_BOSQUE],
    ['Luis', USERS.luis, LOS_PINOS],
  ] as const) {
    test(`F1-0${name === 'Pedro' ? 3 : 4} una sola membresía (${name}): entra directo, sin pantalla de selección, al conjunto ${complex}`, { tag: ['@FR-1.2', '@FR-1.4'] }, async ({ page }) => {
      const c = new ComplexPage(page);
      await c.startLogin(email, DEMO_PASSWORD);
      await expect(c.home).toBeVisible();
      await expect(c.heading).toHaveCount(0);
      expect(await c.activeComplex()).toContain(complex);
    });
  }

  test('F1-05 "Continuar" está deshabilitado sin elegir (0 elegidos) y se habilita al elegir uno (1 elegido)', { tag: ['@FR-1.5'] }, async ({ page }) => {
    const c = new ComplexPage(page);
    await c.startLogin(USERS.andres, DEMO_PASSWORD);
    await expect(c.options).toHaveCount(2);
    await expect(c.continueButton).toBeDisabled();
    await c.options.filter({ hasText: LOS_PINOS }).click();
    await expect(c.continueButton).toBeEnabled();
  });

  test('F1-06 Andrés elige Los Pinos: entra como residente (ve "Accesos", no ve "Validar")', { tag: ['@FR-1.3', '@FR-1.4'] }, async ({ page }) => {
    const c = new ComplexPage(page);
    await c.startLogin(USERS.andres, DEMO_PASSWORD);
    await c.choose(LOS_PINOS);
    expect(await c.activeComplex()).toContain(LOS_PINOS);
    await expect(c.roleLabel).toHaveText('Residente');
    await expect(c.link('Accesos')).toBeVisible();
    await expect(c.link('Validar')).toHaveCount(0);
  });

  test('F1-07 Andrés elige Alto del Bosque: entra como guardia (ve "Validar", no ve "Accesos")', { tag: ['@FR-1.3', '@FR-1.4'] }, async ({ page }) => {
    const c = new ComplexPage(page);
    await c.startLogin(USERS.andres, DEMO_PASSWORD);
    await c.choose(ALTO_DEL_BOSQUE);
    expect(await c.activeComplex()).toContain(ALTO_DEL_BOSQUE);
    await expect(c.roleLabel).toHaveText('Portería');
    await expect(c.link('Validar')).toBeVisible();
    await expect(c.link('Accesos')).toHaveCount(0);
  });

  test('F1-08 Andrés cambia de conjunto desde el selector sin volver a iniciar sesión: cambian el rol y el menú', { tag: ['@FR-1.6'] }, async ({ page }) => {
    const c = new ComplexPage(page);
    await c.startLogin(USERS.andres, DEMO_PASSWORD);
    await c.choose(LOS_PINOS);
    await expect(c.link('Accesos')).toBeVisible();

    await c.switchTo(ALTO_DEL_BOSQUE);
    await expect(c.link('Validar')).toBeVisible();
    await expect(c.link('Accesos')).toHaveCount(0);
    await expect(c.roleLabel).toHaveText('Portería');

    await c.switchTo(LOS_PINOS);
    await expect(c.link('Accesos')).toBeVisible();
    await expect(c.link('Validar')).toHaveCount(0);
    await expect(c.roleLabel).toHaveText('Residente');
  });

  test('F1-09 guardia del conjunto propio (Luis, Los Pinos) valida un QR de Los Pinos: se acepta (control)', { tag: ['@FR-1.7'] }, async ({ actor }) => {
    const sofia = new ResidentPages(await actor(USERS.sofia, LOS_PINOS));
    const luis = new GatePage(await actor(USERS.luis));
    const code = await sofia.createQrPass(uniqueName('Visita F1-09'));
    await luis.open();
    await luis.prepareQr(code);
    expect(await luis.submit()).toEqual({ valid: true, reason: '' });
  });

  test('F1-10 Andrés como guardia de Alto del Bosque valida un QR de Los Pinos: se rechaza y el pase no se consume (Luis aún lo acepta)', { tag: ['@FR-1.7', '@FR-1.8'] }, async ({ actor }) => {
    const sofia = new ResidentPages(await actor(USERS.sofia, LOS_PINOS));
    const andres = new GatePage(await actor(USERS.andres, ALTO_DEL_BOSQUE));
    const luis = new GatePage(await actor(USERS.luis));
    const code = await sofia.createQrPass(uniqueName('Visita F1-10'));

    await andres.open();
    await andres.prepareQr(code);
    expect(await andres.submit()).toEqual({ valid: false, reason: NOT_VALIDATED });

    await luis.open();
    await luis.prepareQr(code);
    expect(await luis.submit()).toEqual({ valid: true, reason: '' });
  });
});
