/**
 * F5 · Validar el mismo pase al mismo tiempo (concurrencia).
 *
 * Caja negra por la UI del sistema desplegado: un residente (Pedro, Alto del
 * Bosque) crea el pase y dos o tres porterías del mismo conjunto (Marta y
 * Andrés, guardias, y a veces un segundo dispositivo de Marta) lo validan a la
 * vez. Cada prueba crea su propio pase con un nombre o documento único.
 *
 * El orden en que llegan las validaciones no se controla (es lo que se
 * prueba): los oráculos valen para cualquier orden ("exactamente una").
 */
import { ALTO_DEL_BOSQUE, LOS_PINOS, USERS, expect, test, uniqueDocument, uniqueName } from '../support/fixtures';
import { GatePage, submitTogether, type GateOutcome } from '../pages/GatePage';
import { ResidentPages } from '../pages/ResidentPages';

const ALREADY_USED = 'Este pase ya fue utilizado (es de un solo uso).';
const CANCELLED = 'El residente revocó este pase.';

const valids = (outcomes: GateOutcome[]) => outcomes.filter((o) => o.valid).length;

test.describe('F5 · Validar el mismo pase al mismo tiempo', () => {
  let resident: ResidentPages;
  let marta: GatePage;
  let andres: GatePage;

  test.beforeEach(async ({ actor }) => {
    resident = new ResidentPages(await actor(USERS.pedro));
    marta = new GatePage(await actor(USERS.marta));
    andres = new GatePage(await actor(USERS.andres, ALTO_DEL_BOSQUE));
  });

  test('F5-01 una sola portería valida un QR nuevo: se acepta (control, n = 1)', { tag: ['@FR-5.1'] }, async () => {
    const code = await resident.createQrPass(uniqueName('Visita F5-01'));
    await marta.prepareQr(code);
    expect(await marta.submit()).toEqual({ valid: true, reason: '' });
  });

  test('F5-02 dos porterías validan el mismo QR a la vez: una lo acepta y la otra ve "ya fue utilizado" (n = 2, 3 rondas)', { tag: ['@FR-5.1', '@FR-5.6'] }, async () => {
    for (let round = 1; round <= 3; round++) {
      const code = await resident.createQrPass(uniqueName(`Visita F5-02 r${round}`));
      await marta.prepareQr(code);
      await andres.prepareQr(code);
      const outcomes = await submitTogether([marta, andres]);
      expect(valids(outcomes), `ronda ${round}: ${JSON.stringify(outcomes)}`).toBe(1);
      expect(outcomes.find((o) => !o.valid)?.reason).toBe(ALREADY_USED);
    }
  });

  test('F5-03 después de dos validaciones simultáneas el residente ve el pase en "Usadas" y ya no en "Activas"', { tag: ['@FR-5.2'] }, async () => {
    const name = uniqueName('Visita F5-03');
    const code = await resident.createQrPass(name);
    await marta.prepareQr(code);
    await andres.prepareQr(code);
    expect(valids(await submitTogether([marta, andres]))).toBe(1);

    await expect(await resident.listTab('Usadas')).toContainText(name);
    await expect(await resident.listTab('Activas')).not.toContainText(name);
  });

  test('F5-04 tres porterías validan el mismo QR a la vez: exactamente una lo acepta (n = 3)', { tag: ['@FR-5.1', '@FR-5.6'] }, async ({ actor }) => {
    const martaSecondDevice = new GatePage(await actor(USERS.marta));
    const code = await resident.createQrPass(uniqueName('Visita F5-04'));
    for (const g of [marta, andres, martaSecondDevice]) await g.prepareQr(code);
    const outcomes = await submitTogether([marta, andres, martaSecondDevice]);
    expect(valids(outcomes), JSON.stringify(outcomes)).toBe(1);
    expect(outcomes.filter((o) => !o.valid).map((o) => o.reason)).toEqual([ALREADY_USED, ALREADY_USED]);
  });

  test('F5-05 dos porterías validan la misma preautorización por documento a la vez: exactamente una la acepta', { tag: ['@FR-5.3'] }, async () => {
    const doc = uniqueDocument();
    await resident.createPreAuth(uniqueName('Visita F5-05'), doc);
    await marta.prepareDocument(doc);
    await andres.prepareDocument(doc);
    const outcomes = await submitTogether([marta, andres]);
    test.info().annotations.push({ type: 'resultado', description: JSON.stringify(outcomes) });
    expect(valids(outcomes), JSON.stringify(outcomes)).toBe(1);
  });

  test('F5-06 un pase revocado se rechaza en las dos porterías aunque lo validen a la vez', { tag: ['@FR-5.4'] }, async () => {
    const code = await resident.createQrPass(uniqueName('Visita F5-06'));
    await (await resident.prepareRevoke()).click();
    expect((await resident.revokeOutcome()).revoked).toBe(true);

    await marta.prepareQr(code);
    await andres.prepareQr(code);
    const outcomes = await submitTogether([marta, andres]);
    expect(outcomes).toEqual([{ valid: false, reason: CANCELLED }, { valid: false, reason: CANCELLED }]);
  });

  test('F5-07 un pase ya usado se rechaza en las dos porterías aunque lo validen a la vez', { tag: ['@FR-5.1', '@FR-5.6'] }, async () => {
    const code = await resident.createQrPass(uniqueName('Visita F5-07'));
    await marta.prepareQr(code);
    expect((await marta.submit()).valid).toBe(true);

    await marta.prepareQr(code);
    await andres.prepareQr(code);
    const outcomes = await submitTogether([marta, andres]);
    expect(outcomes).toEqual([{ valid: false, reason: ALREADY_USED }, { valid: false, reason: ALREADY_USED }]);
  });

  /**
   * Tabla de decisión del resultado cuando el residente revoca mientras portería valida:
   *   validación | revocación | ¿permitido?
   *   aceptada   | falla      | sí (el pase queda usado)
   *   rechazada  | aplicada   | sí (motivo "revocó")
   *   aceptada   | aplicada   | NO (entró con un pase revocado)
   *   rechazada  | falla      | NO (nadie ganó)
   */
  test('F5-08 el residente revoca al mismo tiempo que portería valida: nunca ganan las dos', { tag: ['@FR-5.5'] }, async () => {
    for (let round = 1; round <= 3; round++) {
      const code = await resident.createQrPass(uniqueName(`Visita F5-08 r${round}`));
      const confirm = await resident.prepareRevoke();
      await marta.prepareQr(code);
      const [gate] = await Promise.all([marta.submit(), confirm.click()]);
      const revoke = await resident.revokeOutcome();
      const detail = `ronda ${round}: portería=${JSON.stringify(gate)} revocación=${JSON.stringify(revoke)}`;
      test.info().annotations.push({ type: 'resultado', description: detail });
      expect(gate.valid !== revoke.revoked, detail).toBe(true);
      if (!gate.valid) expect(gate.reason, detail).toBe(CANCELLED);
    }
  });

  // Bajo simultaneidad real el motivo de la portería que pierde depende del orden exacto
  // (se observaron las dos variantes). Aquí la segunda portería llega justo después de que
  // la primera aceptó: es el caso de la que pierde la carrera, y es reproducible.
  test('F5-09 con preautorización, la portería que llega un instante tarde ve "ya fue utilizado"', { tag: ['@FR-5.6'] }, async () => {
    const doc = uniqueDocument();
    await resident.createPreAuth(uniqueName('Visita F5-09'), doc);
    await marta.prepareDocument(doc);
    await andres.prepareDocument(doc);
    expect((await marta.submit()).valid).toBe(true);
    const late = await andres.submit();
    test.info().annotations.push({ type: 'resultado', description: JSON.stringify(late) });
    expect(late, 'hallazgo H-F5-1').toEqual({ valid: false, reason: ALREADY_USED });
  });

  test('F5-10 si portería ya usó el pase, el residente que intenta revocarlo ve que ya fue usado', { tag: ['@FR-5.7'] }, async () => {
    const code = await resident.createQrPass(uniqueName('Visita F5-10'));
    // El residente sigue viendo su pase abierto mientras portería lo usa.
    await marta.prepareQr(code);
    expect((await marta.submit()).valid).toBe(true);

    await (await resident.prepareRevoke()).click();
    const revoke = await resident.revokeOutcome();
    test.info().annotations.push({ type: 'resultado', description: JSON.stringify(revoke) });
    expect(revoke.revoked).toBe(false);
    expect(revoke.message, 'hallazgo H-F5-2').toMatch(/ya fue (usado|utilizado)/i);
  });

  test('F5-11 dos residentes de la misma unidad abren el mismo QR a la vez: ven el mismo código y leerlo no lo consume', { tag: ['@FR-5.8'] }, async ({ actor }) => {
    // Sofía y Andrés viven en A-102 (Los Pinos); Luis es el guardia de Los Pinos.
    const sofia = new ResidentPages(await actor(USERS.sofia, LOS_PINOS));
    const andresResident = new ResidentPages(await actor(USERS.andres, LOS_PINOS));
    const luis = new GatePage(await actor(USERS.luis));
    const name = uniqueName('Visita F5-11');
    const code = await sofia.createQrPass(name);

    const [seenBySofia, seenByAndres] = await Promise.all([sofia.openPass(name), andresResident.openPass(name)]);
    expect(seenBySofia).toEqual({ code, status: '✓ Activa' });
    expect(seenByAndres).toEqual({ code, status: '✓ Activa' });

    await luis.prepareQr(code);
    expect(await luis.submit()).toEqual({ valid: true, reason: '' });
    expect((await andresResident.openPass(name, 'Usadas')).status).toBe('Usada');
  });
});
