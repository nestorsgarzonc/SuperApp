/**
 * F4 · Validar un pase en portería.
 *
 * Caja negra por la UI del sistema desplegado (y por el API del gateway solo
 * para lo que la UI no deja intentar). Pedro (residente B-201, Alto del Bosque)
 * crea el pase y Marta (guardia de Alto del Bosque) lo valida. El veredicto se
 * lee en el borde: el resultado en la pantalla de portería, el estado del pase
 * para el residente, la bandeja de avisos del residente, el Historial del
 * guardia y el código HTTP del API.
 *
 * Técnicas: partición de equivalencia (método y código), valores límite
 * (campo vacío, solo espacios, 1 carácter), transición de estados del pase
 * (Próxima → Activa → Usada; Activa → Revocada; Activa → Vencida) y tabla de
 * decisión por rol (residente, guardia, administrador).
 */
import type { Page } from '@playwright/test';
import { DEMO_PASSWORD, USERS, expect, test, uniqueDocument, uniqueName } from '../support/fixtures';
import { GatePage } from '../pages/GatePage';
import { ResidentPages } from '../pages/ResidentPages';
import { GateDetailPage, HistoryPage, InboxPage, ResidentWindowPage, apiValidateAs } from '../pages/PorteriaPages';

const ALREADY_USED = 'Este pase ya fue utilizado (es de un solo uso).';
const CANCELLED = 'El residente revocó este pase.';
const NOT_VALIDATED = 'No se pudo validar el pase. Verifica el código o valídalo por documento.';
const NO_AUTHORIZATION = 'No hay una autorización vigente para este documento.';
const NOT_YET_VALID = /^El pase aún no está vigente\. Empieza .+\.$/;
const EXPIRED = /^El pase venció .+\.$/;
const VISITOR_AT_GATE = 'Visitante en portería';
const ANA = 'ana.garcia@demo.test'; // residente A-101, Los Pinos
const CARLOS = 'carlos.rojas@demo.test'; // administrador, Los Pinos

/** Fecha (AAAA-MM-DD) en Bogotá: la ventana del pase no puede cruzar la medianoche. */
const bogotaDay = (d: Date) => new Intl.DateTimeFormat('en-CA', { timeZone: 'America/Bogota' }).format(d);

/** Inicio del minuto siguiente + `extra` minutos (el formulario trabaja en minutos). */
const nextMinute = (extra = 0) => {
  const d = new Date();
  d.setSeconds(0, 0);
  return new Date(d.getTime() + (1 + extra) * 60_000);
};

test.describe('F4 · Validar un pase en portería', () => {
  let pedro: ResidentPages;
  let pedroPage: Page;
  let marta: GatePage;
  let martaDetail: GateDetailPage;

  test.beforeEach(async ({ actor }) => {
    pedroPage = await actor(USERS.pedro);
    pedro = new ResidentPages(pedroPage);
    const martaPage = await actor(USERS.marta);
    marta = new GatePage(martaPage);
    martaDetail = new GateDetailPage(martaPage);
  });

  test('F4-01 el guardia valida un QR activo de su conjunto: "✓ Pase válido" con el visitante y la unidad', { tag: ['@FR-4.1'] }, async () => {
    const visitor = uniqueName('Visita F4-01');
    const code = await pedro.createQrPass(visitor);
    await marta.prepareQr(code);
    expect(await marta.submit()).toEqual({ valid: true, reason: '' });
    const shown = await martaDetail.validDetails();
    expect(shown.visitor).toBe(visitor);
    expect(shown.unit).toContain('B-201');
  });

  test('F4-02 Activa → Usada: la validación consume el pase; la segunda se rechaza y el residente lo ve en "Usadas"', { tag: ['@FR-4.2'] }, async () => {
    const visitor = uniqueName('Visita F4-02');
    const code = await pedro.createQrPass(visitor);
    await marta.prepareQr(code);
    expect((await marta.submit()).valid).toBe(true);
    await marta.prepareQr(code);
    expect(await marta.submit()).toEqual({ valid: false, reason: ALREADY_USED });
    expect(await new ResidentWindowPage(pedroPage).tabOf(visitor)).toBe('Usadas');
  });

  test('F4-03 Activa → Revocada: un pase que el residente revocó se rechaza con "El residente revocó este pase"', { tag: ['@FR-4.3'] }, async () => {
    const visitor = uniqueName('Visita F4-03');
    const code = await pedro.createQrPass(visitor);
    await (await pedro.prepareRevoke()).click();
    expect((await pedro.revokeOutcome()).revoked).toBe(true);
    await marta.prepareQr(code);
    expect(await marta.submit()).toEqual({ valid: false, reason: CANCELLED });
    // El rechazo no lo vuelve "Usada": sigue revocado (pestaña Vencidas, que agrupa vencidas y revocadas).
    expect(await new ResidentWindowPage(pedroPage).tabOf(visitor)).toBe('Vencidas');
  });

  test('F4-04 un código que no existe se rechaza con el mensaje genérico', { tag: ['@FR-4.4'] }, async () => {
    await marta.prepareQr(`SA-NOEXISTE-${Date.now().toString(36).toUpperCase()}`);
    expect(await marta.submit()).toEqual({ valid: false, reason: NOT_VALIDATED });
  });

  test('F4-05 valores límite del campo: vacío y solo espacios no se envían; 1 carácter sí se valida', { tag: ['@FR-4.5'] }, async () => {
    // 0 caracteres (QR)
    await marta.prepareQr('');
    await martaDetail.validateButton.click();
    await expect(martaDetail.formError).toContainText('Escribe o escanea el código del pase');
    await expect(martaDetail.okHeading.or(martaDetail.badHeading)).toHaveCount(0);
    // Solo espacios (QR): se trata como vacío
    await marta.prepareQr('   ');
    await martaDetail.validateButton.click();
    await expect(martaDetail.formError).toContainText('Escribe o escanea el código del pase');
    await expect(martaDetail.okHeading.or(martaDetail.badHeading)).toHaveCount(0);
    // 1 carácter: se envía y el sistema responde (no existe)
    await marta.prepareQr('X');
    expect(await marta.submit()).toEqual({ valid: false, reason: NOT_VALIDATED });
    // 0 caracteres (documento)
    await marta.prepareDocument('');
    await martaDetail.validateButton.click();
    await expect(martaDetail.formError).toContainText('Escribe el número de documento del visitante');
    await expect(martaDetail.okHeading.or(martaDetail.badHeading)).toHaveCount(0);
  });

  test('F4-06 por documento: una preautorización vigente se acepta; un documento sin preautorización se rechaza', { tag: ['@FR-4.6'] }, async () => {
    const document = await pedro.createPreAuth(uniqueName('Visita F4-06'), uniqueDocument());
    await marta.prepareDocument(document);
    expect(await marta.submit()).toEqual({ valid: true, reason: '' });
    await marta.prepareDocument(`9${uniqueDocument()}`);
    expect(await marta.submit()).toEqual({ valid: false, reason: NO_AUTHORIZATION });
  });

  test('F4-07 Próxima → Activa: un QR que aún no empieza se rechaza sin consumirse y se acepta cuando empieza', { tag: ['@FR-4.7'] }, async () => {
    test.setTimeout(300_000);
    const visitor = uniqueName('Visita F4-07');
    const from = nextMinute(1); // entre 1 y 2 minutos en el futuro
    const until = new Date(from.getTime() + 30 * 60_000);
    test.skip(bogotaDay(new Date()) !== bogotaDay(until), 'la ventana cruzaría la medianoche');
    const code = await new ResidentWindowPage(pedroPage).createQrPassWithWindow(visitor, from, until);
    await marta.prepareQr(code);
    const before = await marta.submit();
    expect(before.valid).toBe(false);
    expect(before.reason).toMatch(NOT_YET_VALID);
    // Espera observable: el residente ve el pase "✓ Activa" (no un tiempo fijo).
    await new ResidentWindowPage(pedroPage).waitForStatus(visitor, 'Activas', /^✓ Activa$/);
    await marta.prepareQr(code);
    expect(await marta.submit()).toEqual({ valid: true, reason: '' });
  });

  test('F4-08 Activa → Vencida: un QR cuya ventana terminó se rechaza con "El pase venció"', { tag: ['@FR-4.7'] }, async () => {
    test.setTimeout(300_000);
    const visitor = uniqueName('Visita F4-08');
    const until = nextMinute(0); // termina en menos de 1 minuto
    const from = new Date(until.getTime() - 60_000);
    test.skip(bogotaDay(from) !== bogotaDay(until), 'la ventana cruzaría la medianoche');
    const code = await new ResidentWindowPage(pedroPage).createQrPassWithWindow(visitor, from, until);
    // Espera observable: el residente ve el pase "Vencida".
    await new ResidentWindowPage(pedroPage).waitForStatus(visitor, 'Vencidas', /^Vencida$/);
    await marta.prepareQr(code);
    const after = await marta.submit();
    expect(after.valid).toBe(false);
    expect(after.reason).toMatch(EXPIRED);
  });

  test('F4-09 tabla de decisión por rol, residente: no tiene "Validar" en el menú y el API le responde 403', { tag: ['@FR-4.8'] }, async ({ request }) => {
    await expect(pedroPage.getByRole('link', { name: 'Validar', exact: true })).toHaveCount(0);
    const code = await pedro.createQrPass(uniqueName('Visita F4-09'));
    const asResident = await apiValidateAs(request, USERS.pedro, DEMO_PASSWORD, { method: 'QR', qr_code: code });
    expect(asResident.status).toBe(403);
    expect(asResident.json.success).toBe(false);
    // El intento del residente no consumió el pase: el guardia todavía lo acepta.
    await marta.prepareQr(code);
    expect(await marta.submit()).toEqual({ valid: true, reason: '' });
  });

  test('F4-10 tabla de decisión por rol, administrador: el API le permite validar un pase de su conjunto', { tag: ['@FR-4.8'] }, async ({ actor, request }) => {
    const ana = new ResidentPages(await actor(ANA));
    const code = await ana.createQrPass(uniqueName('Visita F4-10'));
    const asAdmin = await apiValidateAs(request, CARLOS, DEMO_PASSWORD, { method: 'QR', qr_code: code });
    expect(asAdmin.status).toBe(200);
    expect(asAdmin.json.data?.valid).toBe(true);
  });

  test('F4-11 la validación exitosa avisa a la unidad ("Visitante en portería"); un rechazo no avisa', { tag: ['@FR-4.9'] }, async () => {
    const rejected = uniqueName('Visita F4-11 revocada');
    const rejectedCode = await pedro.createQrPass(rejected);
    await (await pedro.prepareRevoke()).click();
    expect((await pedro.revokeOutcome()).revoked).toBe(true);
    const accepted = uniqueName('Visita F4-11');
    const acceptedCode = await pedro.createQrPass(accepted);

    await marta.prepareQr(rejectedCode);
    expect((await marta.submit()).valid).toBe(false);
    await marta.prepareQr(acceptedCode);
    expect((await marta.submit()).valid).toBe(true);

    const inbox = new InboxPage(pedroPage);
    const item = await inbox.waitFor(VISITOR_AT_GATE, `${accepted} ingresó a`);
    await expect(item).toHaveCount(1);
    await expect(item).toContainText('B-201');
    // El aviso del pase aceptado ya llegó; el del rechazado no existe.
    expect(await inbox.count(VISITOR_AT_GATE, `${rejected} ingresó a`)).toBe(0);
  });

  test('F4-12 la bitácora: el ingreso que registra el guardia queda en el Historial como "Ingreso" "Autorizado" con visitante y unidad', { tag: ['@FR-4.10'] }, async () => {
    const visitor = uniqueName('Visita F4-12');
    const code = await pedro.createQrPass(visitor);
    await marta.prepareQr(code);
    expect((await marta.submit()).valid).toBe(true);
    await martaDetail.registerEntry();

    const entry = await new HistoryPage(martaDetail.page).rowFor(visitor, 'Ingreso');
    await expect(entry).toContainText('✓ Autorizado');
    await expect(entry).toContainText('B-201');
    await expect(entry).toContainText('Marta Ruiz');
  });

  test('F4-13 la bitácora: un pase del conjunto rechazado (ya usado) queda como "Intento" "Denegado" con el visitante y la unidad del pase', { tag: ['@FR-4.11'] }, async () => {
    const visitor = uniqueName('Visita F4-13');
    const code = await pedro.createQrPass(visitor);
    await marta.prepareQr(code);
    expect((await marta.submit()).valid).toBe(true); // primera vez: se acepta
    await marta.prepareQr(code);
    expect(await marta.submit()).toEqual({ valid: false, reason: ALREADY_USED }); // intento denegado

    const attempt = await new HistoryPage(martaDetail.page).latest('Intento');
    await expect(attempt).toContainText('✕ Denegado');
    await expect(attempt).toContainText(visitor);
    await expect(attempt).toContainText('B-201');
  });
});
