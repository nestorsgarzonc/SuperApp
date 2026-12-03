/**
 * Flujos de negocio que cruzan front → gateway → auth y control-de-accesos (+ Postgres).
 * FL-01 escenario principal · FL-02 flujo de error. Todo real; el actor es el código del front.
 */
import { describe, expect, it } from 'vitest';
import { accessApi } from '../src/modules/control-de-accesos/api';
import { rejectText, grantView } from '../src/modules/control-de-accesos/types';
import { ApiError, getSession } from '../src/shared/api/client';
import { toApiDateTime } from '../src/shared/format';
import { AccessGrant, ErrorEnvelope, Ok, ValidateResult } from './support/contract';
import { ANA, LOS_PINOS, LUIS, signInAs, tap, unique, windowFromNow } from './support/harness';

async function anaCreatesQrPass(name: string) {
  const ana = await signInAs(ANA);
  const w = windowFromNow(-1, 120);
  const grant = await accessApi.createGrant({
    unit_id: ana.unitId, method: 'QR', visitor_type: 'VISITOR', visitor_name: name,
    valid_from: toApiDateTime(w.from.day, w.from.time), valid_until: toApiDateTime(w.until.day, w.until.time),
  });
  return { ana, grant };
}

describe('FL-01 · escenario principal: login → crear pase QR → portería lo valida', () => {
  it('FL-01 el residente crea un QR, el guardia lo valida una vez y el pase queda USED', async () => {
    const wire = tap();
    const name = unique('Visita FL-01');

    // 1. Ana (residente) inicia sesión y genera el pase.
    const { grant } = await anaCreatesQrPass(name);
    Ok(AccessGrant).parse(wire.last('/access-grants')!.responseBody);
    expect(grant.qr_code_hash).toBeTruthy();
    expect(grantView(grant)).toBe('active');

    // 2. Luis (guardia del mismo conjunto) inicia sesión y valida el código.
    const luis = await signInAs(LUIS);
    expect(luis).toMatchObject({ role: 'GUARD', complexId: LOS_PINOS });
    const result = await accessApi.validateQR(luis.complexId, `  ${grant.qr_code_hash}  `);
    const sent = wire.last('/access-grants/validate')!;
    expect(sent.requestBody).toEqual({ complex_id: LOS_PINOS, method: 'QR', qr_code: grant.qr_code_hash });
    expect(ValidateResult.parse(result)).toMatchObject({ valid: true, visitor_name: name, unit_name: 'A-101' });

    // 3. Del otro lado: Ana ve su pase consumido.
    await signInAs(ANA);
    const stored = Ok(AccessGrant).parse({ success: true, data: await accessApi.getGrant(grant.id) }).data;
    expect(stored.status).toBe('USED');
    expect(stored.used_at).toBeTruthy();
    expect(grantView(stored)).toBe('expired');
  });
});

describe('FL-02 · flujo de error: pase reutilizado, revocado o validado por quien no debe', () => {
  it('FL-02a un segundo escaneo del mismo QR se rechaza con ALREADY_USED y el front muestra el motivo', async () => {
    const { grant } = await anaCreatesQrPass(unique('Visita FL-02a'));
    const luis = await signInAs(LUIS);
    expect((await accessApi.validateQR(luis.complexId, grant.qr_code_hash!)).valid).toBe(true);

    const again = ValidateResult.parse(await accessApi.validateQR(luis.complexId, grant.qr_code_hash!));
    expect(again).toMatchObject({ valid: false, reason: 'ALREADY_USED' });
    expect(rejectText(again, (iso) => iso)).toBe('Este pase ya fue utilizado (es de un solo uso).');
  });

  it('FL-02b un pase revocado por el residente se rechaza en portería con CANCELLED', async () => {
    const { grant } = await anaCreatesQrPass(unique('Visita FL-02b'));
    await accessApi.cancelGrant(grant.id);
    expect((await accessApi.getGrant(grant.id)).status).toBe('CANCELLED');

    const luis = await signInAs(LUIS);
    const result = ValidateResult.parse(await accessApi.validateQR(luis.complexId, grant.qr_code_hash!));
    expect(result).toMatchObject({ valid: false, reason: 'CANCELLED' });
    expect(rejectText(result, (iso) => iso)).toBe('El residente revocó este pase.');
  });

  it('FL-02c un residente no puede validar pases: 403 y el pase sigue ACTIVE', async () => {
    const { ana, grant } = await anaCreatesQrPass(unique('Visita FL-02c'));
    const wire = tap();
    const err = await accessApi.validateQR(ana.complexId, grant.qr_code_hash!).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({ status: 403 });
    ErrorEnvelope.parse(wire.last('/access-grants/validate')!.responseBody);
    expect(getSession()?.role).toBe('RESIDENT');
    expect((await accessApi.getGrant(grant.id)).status).toBe('ACTIVE');
  });

  it('FL-02d un código que no existe se rechaza con NOT_FOUND', async () => {
    const luis = await signInAs(LUIS);
    const result = ValidateResult.parse(await accessApi.validateQR(luis.complexId, 'SA-NO-EXISTE-0000'));
    expect(result).toMatchObject({ valid: false, reason: 'NOT_FOUND' });
  });
});
