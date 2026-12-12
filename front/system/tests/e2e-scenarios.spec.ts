/**
 * Escenarios encadenados de extremo a extremo (E2E).
 *
 * Caja negra por la UI del sistema desplegado, con los mismos Page Objects de
 * F1–F4. Pedro (residente B-201, una sola membresía: Alto del Bosque) crea el
 * pase y Marta (guardia de Alto del Bosque) lo valida. El veredicto se lee en
 * el borde: la pantalla de portería, la lista "Accesos" del residente, su
 * bandeja de avisos y el Historial del guardia. Todas las esperas son por
 * condiciones observables. Si el sistema no está arriba, las pruebas salen
 * NO CONCLUYENTE (fixture `available`).
 */
import { ALTO_DEL_BOSQUE, DEMO_PASSWORD, USERS, expect, test, uniqueDocument, uniqueName } from '../support/fixtures';
import { ComplexPage } from '../pages/ComplexPages';
import { QrPassPage } from '../pages/QrPassPage';
import { GatePage } from '../pages/GatePage';
import { GateDetailPage, HistoryPage, InboxPage, ResidentWindowPage } from '../pages/PorteriaPages';

const VISITOR_AT_GATE = 'Visitante en portería';
const ALREADY_USED_OR_NONE = /ya fue utilizado|No hay una autorización vigente/i;

test.describe('Escenarios encadenados E2E', () => {
  test('E2E-01 flujo principal: Pedro entra directo a su conjunto, crea un QR, Marta lo valida y registra el ingreso', {
    tag: ['@FR-1.2', '@FR-2.1', '@FR-4.1', '@FR-4.2', '@FR-4.9', '@FR-4.10'],
  }, async ({ page, actor }) => {
    const visitor = uniqueName('Carlos Mendoza E2E-01');

    // 1. F1: Pedro tiene una sola membresía, entra sin pantalla de selección.
    const complex = new ComplexPage(page);
    await complex.startLogin(USERS.pedro, DEMO_PASSWORD);
    await expect(complex.home).toBeVisible();
    await expect(complex.heading).toHaveCount(0);
    expect(await complex.activeComplex()).toContain(ALTO_DEL_BOSQUE);

    // 2. F2: Pedro crea un pase QR.
    const qr = new QrPassPage(page);
    await qr.fill({ visitorName: visitor });
    const pass = await qr.submit();
    expect(pass.created).toBe(true);
    if (!pass.created) return;
    expect(pass.name).toBe(visitor);
    expect(pass.code).toBeTruthy();

    // 3. F4: Marta valida el QR y registra el ingreso.
    const martaPage = await actor(USERS.marta);
    const gate = new GatePage(martaPage);
    const detail = new GateDetailPage(martaPage);
    await gate.prepareQr(pass.code);
    expect(await gate.submit()).toEqual({ valid: true, reason: '' });
    const shown = await detail.validDetails();
    expect(shown.visitor).toBe(visitor);
    expect(shown.unit).toContain('B-201');
    await detail.registerEntry();

    // 4. Efectos en el borde.
    // a) Pedro recibe el aviso "Visitante en portería".
    const item = await new InboxPage(page).waitFor(VISITOR_AT_GATE, `${visitor} ingresó a`);
    await expect(item).toHaveCount(1);
    // b) El pase pasa a "Usadas".
    expect(await qr.tabOf(visitor)).toBe('Usadas');
    // c) El Historial de portería tiene el ingreso autorizado.
    const entry = await new HistoryPage(martaPage).rowFor(visitor, 'Ingreso');
    await expect(entry).toContainText('✓ Autorizado');
    await expect(entry).toContainText('B-201');
  });

  test('E2E-02 flujo de excepción: preautorización validada una vez; el segundo intento con el mismo documento se rechaza', {
    tag: ['@FR-3.1', '@FR-4.2', '@FR-4.6', '@FR-4.11'],
  }, async ({ actor }) => {
    const visitor = uniqueName('Andrea López E2E-02');
    const document = uniqueDocument();

    // 1. F3: Pedro crea una preautorización por documento.
    const pedroPage = await actor(USERS.pedro);
    const resident = new ResidentWindowPage(pedroPage);
    await resident.fillPreAuthWithWindow({ visitorName: visitor, document });
    expect(await resident.submitPreAuth()).toMatchObject({ created: true, document });

    // 2. F4: Marta valida el documento por primera vez y registra el ingreso.
    const martaPage = await actor(USERS.marta);
    const gate = new GatePage(martaPage);
    await gate.prepareDocument(document);
    expect(await gate.submit()).toEqual({ valid: true, reason: '' });
    await new GateDetailPage(martaPage).registerEntry();

    // 3. Excepción: el mismo documento otra vez se rechaza.
    await gate.prepareDocument(document);
    const second = await gate.submit();
    expect(second.valid).toBe(false);
    expect(second.reason).toMatch(ALREADY_USED_OR_NONE);

    // 4. Efectos en el borde.
    // a) Pedro recibe un solo aviso: el rechazo no avisa.
    const inbox = new InboxPage(pedroPage);
    await inbox.waitFor(VISITOR_AT_GATE, `${visitor} ingresó a`);
    expect(await inbox.count(VISITOR_AT_GATE, `${visitor} ingresó a`)).toBe(1);
    // b) La preautorización pasa a "Usadas".
    expect(await resident.tabOf(visitor)).toBe('Usadas');
    // c) El Historial tiene el ingreso autorizado y el intento denegado.
    const history = new HistoryPage(martaPage);
    await expect(await history.rowFor(visitor, 'Ingreso')).toContainText('✓ Autorizado');
    const attempt = await history.latest('Intento');
    await expect(attempt).toContainText('✕ Denegado');
  });
});
