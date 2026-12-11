/**
 * F2 · Crear un pase QR para un visitante.
 *
 * Caja negra por la UI del sistema desplegado. Sofía (residente A-102, Los
 * Pinos) crea los pases desde "Nueva autorización". El veredicto se lee en el
 * borde: la página del pase o los mensajes del formulario, la pestaña de
 * "Accesos" donde queda el pase y la campana de los demás residentes.
 * Andrés también es residente de A-102 en Los Pinos; Ana es de A-101.
 *
 * Técnicas: partición de equivalencia (pase válido, tipos de acceso, nombre
 * vacío o con solo espacios, destinatarios del aviso, unidad propia o ajena),
 * valores límite (nombre de 200 y 201 caracteres; fin = inicio y
 * fin = inicio + 1 min; fin un minuto en el pasado) y transición de estados
 * del sistema QR (operativo → caído → operativo).
 */
import { LOS_PINOS, USERS, expect, test, uniqueName } from '../support/fixtures';
import { InboxPage } from '../pages/PorteriaPages';
import { QrPassPage, bogotaDay, hmBogota, setQrSystem } from '../pages/QrPassPage';

const ANA = 'ana.garcia@demo.test'; // residente A-101, Los Pinos
const UNIT = 'A-102';
const NAME_REQUIRED = 'Escribe el nombre del visitante';
const END_AFTER_START = 'Debe ser posterior a la hora de inicio';
const END_PASSED = 'La hora fin ya pasó';
const QR_DOWN = /El sistema de QR no está disponible\. Cambiamos a "Por documento"/;

const tomorrow = () => bogotaDay(new Date(Date.now() + 24 * 3600e3));

test.describe('F2 · Crear un pase QR para un visitante', () => {
  let sofia: QrPassPage;

  test.beforeEach(async ({ actor }) => {
    sofia = new QrPassPage(await actor(USERS.sofia, LOS_PINOS));
  });

  test('F2-01 con nombre y la ventana por defecto se crea el pase: QR, nombre, tipo, unidad, ventana y "✓ Activa"', { tag: ['@FR-2.1'] }, async () => {
    const visitor = uniqueName('Visita F2-01');
    await sofia.fill({ visitorName: visitor });
    const pass = await sofia.submit();
    expect(pass).toMatchObject({ created: true, name: visitor, status: '✓ Activa' });
    if (!pass.created) return;
    expect(pass.info).toContain('Visita');
    expect(pass.window).toMatch(/\d{1,2}:\d{2}.*–.*\d{1,2}:\d{2}/);
    expect(pass.code).not.toBe('');
    expect(pass.info).toContain(UNIT); // H-F2-3: el pase no muestra la unidad
  });

  test('F2-02 con tipo "Domicilio" el pase muestra ese tipo', { tag: ['@FR-2.1'] }, async () => {
    const visitor = uniqueName('Domicilio F2-02');
    await sofia.fill({ visitorName: visitor, type: 'Domicilio' });
    const pass = await sofia.submit();
    expect(pass).toMatchObject({ created: true, name: visitor });
    if (pass.created) expect(pass.info).toContain('Domicilio');
  });

  for (const [id, label, value] of [
    ['F2-03', 'vacío', ''],
    ['F2-04', 'con solo espacios', '   '],
  ] as const) {
    test(`${id} nombre ${label}: el formulario pide el nombre y no se crea el pase`, { tag: ['@FR-2.2'] }, async () => {
      await sofia.fill({ visitorName: value });
      expect(await sofia.submit()).toEqual({ created: false, errors: [NAME_REQUIRED] });
      await expect(sofia.page.getByRole('heading', { name: 'Nueva autorización' })).toBeVisible();
    });
  }

  test('F2-05 nombre de 200 caracteres (máximo): se crea y el pase muestra el nombre completo', { tag: ['@FR-2.3'] }, async () => {
    const base = uniqueName('F2-05');
    const visitor = base + 'x'.repeat(200 - base.length);
    expect(visitor).toHaveLength(200);
    await sofia.fill({ visitorName: visitor });
    expect(await sofia.submit()).toMatchObject({ created: true, name: visitor });
  });

  test('F2-06 nombre de 201 caracteres: el campo solo acepta 200', { tag: ['@FR-2.3'] }, async () => {
    await sofia.open();
    await sofia.nameInput.fill('y'.repeat(201));
    await expect(sofia.nameInput).toHaveValue('y'.repeat(200));
  });

  test('F2-07 fin = inicio (mañana 10:00–10:00): "Debe ser posterior a la hora de inicio" y no se crea', { tag: ['@FR-2.4'] }, async () => {
    await sofia.fill({ visitorName: uniqueName('Visita F2-07'), day: tomorrow(), from: '10:00', until: '10:00' });
    expect(await sofia.submit()).toEqual({ created: false, errors: [END_AFTER_START] });
  });

  test('F2-08 fin = inicio + 1 min (mañana 10:00–10:01): se crea', { tag: ['@FR-2.4'] }, async () => {
    const visitor = uniqueName('Visita F2-08');
    await sofia.fill({ visitorName: visitor, day: tomorrow(), from: '10:00', until: '10:01' });
    const pass = await sofia.submit();
    expect(pass).toMatchObject({ created: true, name: visitor });
    if (pass.created) expect(pass.window).toMatch(/10:00.*–.*10:01/);
  });

  test('F2-09 hora de fin un minuto en el pasado (hoy): "La hora fin ya pasó" y no se crea', { tag: ['@FR-2.5'] }, async () => {
    const until = new Date(Date.now() - 60_000);
    test.skip(bogotaDay(until) !== bogotaDay(new Date()) || hmBogota(until) <= '00:01', 'cerca de la medianoche no hay una ventana de hoy en el pasado');
    await sofia.fill({ visitorName: uniqueName('Visita F2-09'), from: '00:00', until: hmBogota(until) });
    expect(await sofia.submit()).toEqual({ created: false, errors: [END_PASSED] });
  });

  test('F2-10 inicio futuro (mañana): el formulario avisa que aún no estará vigente y el pase queda en "Próximas" como "▲ Pendiente"', { tag: ['@FR-2.6'] }, async () => {
    const visitor = uniqueName('Visita F2-10');
    await sofia.fill({ visitorName: visitor, day: tomorrow(), from: '09:00', until: '11:00' });
    await expect(sofia.notYetValidNotice).toBeVisible();
    expect(await sofia.submit()).toMatchObject({ created: true, name: visitor, status: '▲ Pendiente' });
    expect(await sofia.tabOf(visitor)).toBe('Próximas');
  });

  test('F2-11 al crear el pase, Andrés (A-102) recibe "Acceso autorizado" y Sofía, que lo creó, no', { tag: ['@FR-2.7'] }, async ({ actor }) => {
    const visitor = uniqueName('Visita F2-11');
    await sofia.fill({ visitorName: visitor });
    expect(await sofia.submit()).toMatchObject({ created: true });
    const andres = new InboxPage(await actor(USERS.andres, LOS_PINOS));
    await andres.waitFor('Acceso autorizado', `Se autorizó el ingreso de ${visitor} a ${UNIT}`);
    // El aviso de Andrés ya llegó: si Sofía fuera a recibirlo, ya estaría.
    expect(await new InboxPage(sofia.page).count('Acceso autorizado', visitor)).toBe(0);
  });

  test('F2-12 el pase solo se ve en la unidad que lo creó: Andrés (A-102) lo ve en "Activas" y Ana (A-101) no lo ve', { tag: ['@FR-2.8'] }, async ({ actor }) => {
    const visitor = uniqueName('Visita F2-12');
    await sofia.fill({ visitorName: visitor });
    expect(await sofia.submit()).toMatchObject({ created: true });
    expect(await new QrPassPage(await actor(USERS.andres, LOS_PINOS)).tabOf(visitor)).toBe('Activas');
    expect(await new QrPassPage(await actor(ANA)).tabOf(visitor)).toBeNull();
  });

  test('F2-13 operativo → caído → operativo: con el sistema QR caído no se emite el pase y el formulario pasa a "Por documento"', { tag: ['@FR-2.9'] }, async ({ request }) => {
    const visitor = uniqueName('Visita F2-13');
    try {
      await setQrSystem(request, 'DOWN');
      await sofia.open();
      await sofia.nameInput.fill(visitor);
      expect(await sofia.submit()).toMatchObject({ created: false, errors: [expect.stringMatching(QR_DOWN)] });
      await expect(sofia.page.getByRole('radio', { name: 'Por documento' })).toHaveAttribute('aria-checked', 'true');
      expect(await sofia.tabOf(visitor)).toBeNull();
    } finally {
      await setQrSystem(request, 'UP');
    }
    const again = uniqueName('Visita F2-13b');
    await sofia.fill({ visitorName: again });
    expect(await sofia.submit()).toMatchObject({ created: true, name: again });
  });
});
