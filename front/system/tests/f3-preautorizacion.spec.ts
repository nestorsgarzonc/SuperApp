/**
 * F3 · Crear una preautorización con ventana de fechas.
 *
 * Caja negra por la UI del sistema desplegado. Pedro (residente B-201, Alto del
 * Bosque) crea la preautorización "Por documento" y Marta (guardia de Alto del
 * Bosque) la valida con ese documento. El veredicto se lee en el borde: la
 * página del pase o los mensajes del formulario, el estado del pase para el
 * residente y el resultado en la pantalla de portería.
 *
 * Técnicas: partición de equivalencia (clase válida; nombre o documento
 * faltante, una clase inválida por caso), valores límite (fin = inicio y
 * fin = inicio + 1 min) y transición de estados de la ventana
 * (Pendiente → Activa; Activa → Vencida). F4-07 y F4-08 prueban las mismas
 * transiciones con QR; aquí se prueban por documento, que es otro camino.
 */
import type { Page } from '@playwright/test';
import { USERS, expect, test, uniqueDocument, uniqueName } from '../support/fixtures';
import { GatePage } from '../pages/GatePage';
import { ResidentWindowPage } from '../pages/PorteriaPages';

const NOT_YET_VALID = /^El pase aún no está vigente\. Empieza .+\.$/;
const EXPIRED = /^El pase venció .+\.$/;

/** Fecha (AAAA-MM-DD) en Bogotá; la ventana no puede cruzar la medianoche. */
const bogotaDay = (d: Date) => new Intl.DateTimeFormat('en-CA', { timeZone: 'America/Bogota' }).format(d);
const tomorrow = () => bogotaDay(new Date(Date.now() + 24 * 3600e3));

/** Inicio del minuto siguiente + `extra` minutos (el formulario trabaja en minutos). */
const nextMinute = (extra = 0) => {
  const d = new Date();
  d.setSeconds(0, 0);
  return new Date(d.getTime() + (1 + extra) * 60_000);
};

test.describe('F3 · Crear una preautorización con ventana de fechas', () => {
  let pedroPage: Page;
  let pedro: ResidentWindowPage;
  let marta: GatePage;

  test.beforeEach(async ({ actor }) => {
    pedroPage = await actor(USERS.pedro);
    pedro = new ResidentWindowPage(pedroPage);
    marta = new GatePage(await actor(USERS.marta));
  });

  test('F3-01 crear una preautorización válida muestra el pase con el documento y la ventana', { tag: ['@FR-3.1'] }, async () => {
    const visitorName = uniqueName('Visita F3-01');
    const document = uniqueDocument();
    await pedro.fillPreAuthWithWindow({ visitorName, document });
    const result = await pedro.submitPreAuth();
    expect(result).toMatchObject({ created: true, document });
    if (result.created) expect(result.window).toMatch(/\d{1,2}:\d{2}.*–.*\d{1,2}:\d{2}/);
    await expect(pedroPage.getByRole('heading', { name: visitorName })).toBeVisible();
  });

  test('F3-02 sin nombre del visitante no se crea la preautorización', { tag: ['@FR-3.2'] }, async () => {
    await pedro.fillPreAuthWithWindow({ visitorName: '', document: uniqueDocument() });
    expect(await pedro.submitPreAuth()).toEqual({ created: false, errors: ['Escribe el nombre del visitante'] });
  });

  test('F3-03 sin documento del visitante no se crea la preautorización', { tag: ['@FR-3.2'] }, async () => {
    await pedro.fillPreAuthWithWindow({ visitorName: uniqueName('Visita F3-03'), document: '' });
    expect(await pedro.submitPreAuth()).toEqual({ created: false, errors: ['El guardia validará con este documento'] });
  });

  test('F3-04 valor límite: hora de fin igual a la de inicio se rechaza', { tag: ['@FR-3.3'] }, async () => {
    await pedro.fillPreAuthWithWindow({ visitorName: uniqueName('Visita F3-04'), document: uniqueDocument(), day: tomorrow(), from: '10:00', until: '10:00' });
    expect(await pedro.submitPreAuth()).toEqual({ created: false, errors: ['Debe ser posterior a la hora de inicio'] });
  });

  test('F3-05 valor límite: hora de fin un minuto después del inicio se acepta', { tag: ['@FR-3.3'] }, async () => {
    const document = uniqueDocument();
    await pedro.fillPreAuthWithWindow({ visitorName: uniqueName('Visita F3-05'), document, day: tomorrow(), from: '10:00', until: '10:01' });
    const result = await pedro.submitPreAuth();
    expect(result).toMatchObject({ created: true, document });
    if (result.created) expect(result.window).toMatch(/10:00.*–.*10:01/);
  });

  test('F3-06 Pendiente → Activa: por documento se rechaza antes del inicio sin consumirse y se acepta cuando empieza', { tag: ['@FR-3.4'] }, async () => {
    test.setTimeout(300_000);
    const visitorName = uniqueName('Visita F3-06');
    const document = uniqueDocument();
    const from = nextMinute(1); // entre 1 y 2 minutos en el futuro
    const until = new Date(from.getTime() + 30 * 60_000);
    test.skip(bogotaDay(new Date()) !== bogotaDay(until), 'la ventana cruzaría la medianoche');
    await pedro.fillPreAuthWithWindow({ visitorName, document, from, until });
    expect(await pedro.submitPreAuth()).toMatchObject({ created: true, document });

    await marta.prepareDocument(document);
    const before = await marta.submit();
    expect(before.valid).toBe(false);
    expect(before.reason).toMatch(NOT_YET_VALID);

    // Espera observable: el residente ve la preautorización "✓ Activa" (no un tiempo fijo).
    await pedro.waitForStatus(visitorName, 'Activas', /^✓ Activa$/);
    await marta.prepareDocument(document);
    expect(await marta.submit()).toEqual({ valid: true, reason: '' });
  });

  test('F3-07 Activa → Vencida: por documento, una preautorización cuya ventana terminó se rechaza con "El pase venció"', { tag: ['@FR-3.4'] }, async () => {
    test.setTimeout(300_000);
    const visitorName = uniqueName('Visita F3-07');
    const document = uniqueDocument();
    const until = nextMinute(0); // termina en menos de 1 minuto
    const from = new Date(until.getTime() - 60_000);
    test.skip(bogotaDay(from) !== bogotaDay(until), 'la ventana cruzaría la medianoche');
    await pedro.fillPreAuthWithWindow({ visitorName, document, from, until });
    expect(await pedro.submitPreAuth()).toMatchObject({ created: true, document });

    // Espera observable: el residente ve la preautorización "Vencida".
    await pedro.waitForStatus(visitorName, 'Vencidas', /^Vencida$/);
    await marta.prepareDocument(document);
    const after = await marta.submit();
    expect(after.valid).toBe(false);
    expect(after.reason).toMatch(EXPIRED);
  });
});
