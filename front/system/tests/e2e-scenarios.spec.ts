import { test, expect } from '../support/fixtures';
import { USERS, LOS_PINOS } from '../support/constants';
import { ComplexPage } from '../pages/ComplexPages';
import { QrPassPage } from '../pages/QrPassPage';
import { GatePage } from '../pages/GatePage';
import { InboxPage, HistoryPage, ResidentWindowPage } from '../pages/PorteriaPages';

test.describe('Escenarios Encadenados End-to-End', () => {

  test('E2E-01 Flujo principal: Residente elige conjunto, crea QR y Guardia lo valida en portería', {
    tag: ['@FR-1.1', '@FR-2.1', '@FR-4.1', '@FR-4.2', '@FR-4.9', '@FR-4.10']
  }, async ({ actor, uniqueName }) => {
    const visitorName = uniqueName('Carlos Mendoza E2E-01');

    // 1. Pedro (Residente) inicia sesión y selecciona "Los Pinos" (F1)
    const pedroPage = await actor(USERS.pedro, LOS_PINOS);
    const complexPage = new ComplexPage(pedroPage);
    expect(await complexPage.getActiveComplex()).toBe('Los Pinos');

    // 2. Pedro crea un pase QR para Carlos Mendoza en la unidad B-201 (F2)
    const qrPage = new QrPassPage(pedroPage);
    await qrPage.fillForm({ visitorName, unit: 'B-201' });
    const { code } = await qrPage.submitAndGetCode();
    expect(code).toBeTruthy();

    // 3. Marta (Guardia) inicia sesión y valida el QR en portería (F4)
    const martaPage = await actor(USERS.marta, LOS_PINOS);
    const gatePage = new GatePage(martaPage);
    await gatePage.prepareQrCode(code);
    const result = await gatePage.submitValidation();

    expect(result.valid).toBe(true);
    expect(result.heading).toContain('✓ Pase válido');
    expect(result.details).toContain(visitorName);

    // 4. Marta registra el ingreso físico en portería (F4)
    await gatePage.confirmEntry();

    // 5. Verificación de efectos secundarios observables en el borde (F4)
    // a) Pedro recibe la notificación en la campana de avisos
    const inbox = new InboxPage(pedroPage);
    await inbox.waitForNotification('Visitante en portería', visitorName);

    // b) El pase de Pedro cambia automáticamente a la pestaña "Usadas"
    await qrPage.switchTab('Usadas');
    expect(await qrPage.hasPassInTab(visitorName, 'Usadas')).toBe(true);

    // c) El registro queda consolidado en el Historial de portería
    const history = new HistoryPage(martaPage);
    await history.open();
    const lastRow = await history.getLastEntry();
    expect(lastRow).toMatchObject({
      visitor: visitorName,
      type: 'Ingreso',
      status: 'Autorizado'
    });
  });

  test('E2E-02 Flujo de excepción: Preautorización validada e intento de re-validación rechazado', {
    tag: ['@FR-3.1', '@FR-4.2', '@FR-4.6', '@FR-4.11']
  }, async ({ actor, uniqueDocument }) => {
    const document = uniqueDocument();
    const visitorName = 'Andrea López E2E-02';

    // 1. Pedro crea una preautorización por documento (F3)
    const pedroPage = await actor(USERS.pedro, LOS_PINOS);
    const residentWindow = new ResidentWindowPage(pedroPage);
    await residentWindow.fillPreAuthWithWindow({ visitorName, document });
    expect(await residentWindow.submitPreAuth()).toMatchObject({ created: true, document });

    // 2. Marta valida por documento en portería por primera vez (F4)
    const martaPage = await actor(USERS.marta, LOS_PINOS);
    const gatePage = new GatePage(martaPage);
    await gatePage.prepareDocument(document);
    const firstAttempt = await gatePage.submitValidation();
    
    expect(firstAttempt.valid).toBe(true);
    await gatePage.confirmEntry();

    // 3. Marta intenta validar exactamente el mismo documento por segunda vez (Excepción)
    await gatePage.prepareDocument(document);
    const secondAttempt = await gatePage.submitValidation();

    expect(secondAttempt.valid).toBe(false);
    expect(secondAttempt.reason).toMatch(/ya fue utilizado|No hay una autorización vigente/i);

    // 4. Verificación de efectos secundarios en el borde
    // a) No se emite una segunda notificación a Pedro
    const inbox = new InboxPage(pedroPage);
    expect(await inbox.countNotifications('Visitante en portería', visitorName)).toBe(1);

    // b) En el Historial de portería se reflejan el Ingreso Autorizado y el Intento Denegado
    const history = new HistoryPage(martaPage);
    await history.open();
    const entries = await history.getRecentEntries(2);
    expect(entries).toMatchObject({ type: 'Intento', status: 'Denegado' });
    expect(entries).toMatchObject({ type: 'Ingreso', status: 'Autorizado' });
  });

});
