/**
 * Contrato del conector K3 (front → gateway) visto desde el CONSUMIDOR.
 *
 * Cada esquema es lo que el código del front necesita para funcionar; se deriva
 * de sus tipos (src/modules/control-de-accesos/types.ts, src/features/auth/api/authApi.ts,
 * src/shared/api/client.ts) y del contrato publicado en docs/api-gateway.md.
 * Las pruebas validan las respuestas REALES del gateway contra estos esquemas.
 */
import { z } from 'zod';

/** ISO 8601 con zona (Z u offset): el front hace new Date(iso) y lo compara con Date.now(). */
export const IsoDateTime = z.string().datetime({ offset: true });
const Uuid = z.string().uuid();
const Jwt = z.string().regex(/^[\w-]+\.[\w-]+\.[\w-]*$/, 'JWT de 3 partes');

/** Sobre de error de gateway y microservicios: el front lo convierte en ApiError(code, message, details). */
export const ErrorEnvelope = z.object({
  success: z.literal(false),
  error: z.object({ code: z.string().min(1), message: z.string().min(1), details: z.record(z.unknown()).optional() }),
});

export const LoginResponse = z.object({
  user: z.object({ id: Uuid, email: z.string().email() }).passthrough(),
  tokens: z.object({ access_token: Jwt, refresh_token: z.string().min(1) }).passthrough(),
});

export const MembershipsResponse = z.object({
  success: z.literal(true),
  data: z.object({
    user_id: Uuid,
    memberships: z.array(z.object({
      complex_id: Uuid,
      complex_name: z.string().min(1),
      role: z.enum(['RESIDENT', 'OWNER', 'GUARD', 'ADMIN']),
      unit_id: Uuid.optional(),
      unit_name: z.string().optional(),
    })),
  }),
});

export const QrSystemStatus = z.object({
  available: z.boolean(),
  state: z.enum(['CLOSED', 'OPEN', 'HALF_OPEN']),
}).passthrough();

export const AccessGrant = z.object({
  id: Uuid,
  complex_id: Uuid,
  unit_id: Uuid,
  created_by: Uuid,
  method: z.enum(['QR', 'PRE_AUTH']),
  visitor_type: z.enum(['VISITOR', 'DELIVERY', 'SERVICE', 'CONTRACTOR', 'GUEST']),
  visitor_name: z.string(),
  status: z.enum(['ACTIVE', 'USED', 'EXPIRED', 'CANCELLED']),
  valid_from: IsoDateTime.optional(),
  valid_until: IsoDateTime,
  created_at: IsoDateTime,
  used_at: IsoDateTime.optional(),
  single_use: z.boolean(),
  qr_code_hash: z.string().min(1).optional(),
}).passthrough();

export const ValidateResult = z.object({
  valid: z.boolean(),
  message: z.string(),
  reason: z.enum(['NOT_FOUND', 'NO_AUTHORIZATION', 'NOT_YET_VALID', 'EXPIRED', 'ALREADY_USED', 'CANCELLED']).optional(),
  visitor_name: z.string().optional(),
  unit_name: z.string().optional(),
}).passthrough();

export const Ok = <T extends z.ZodTypeAny>(data: T) => z.object({ success: z.literal(true), data });
