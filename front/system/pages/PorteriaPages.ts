import { expect, type APIRequestContext, type Locator, type Page } from '@playwright/test';

/**
 * F4 · Validar un pase en portería. Lo que F4 necesita además de GatePage y
 * ResidentPages: el detalle del resultado de la validación, el registro del
 * ingreso, la bitácora (Historial), la bandeja de avisos del residente y un
 * pase QR con una ventana de horas elegida. Todas las esperas son por
 * condiciones visibles; ninguna usa tiempos fijos.
 */

/** Pantalla "Validar pase": lo que se ve además de válido/no válido. */
export class GateDetailPage {
  readonly page: Page;
  constructor(page: Page) {
    this.page = page;
  }

  get okHeading() { return this.page.getByRole('heading', { name: '✓ Pase válido' }); }
  get badHeading() { return this.page.getByRole('heading', { name: '✕ Pase no válido' }); }
  get validateButton() { return this.page.getByRole('button', { name: 'Validar pase' }); }
  /** Mensaje de error del formulario (por ejemplo, campo vacío). */
  get formError() { return this.page.locator('.err, .alert.red, [role="alert"]').first(); }

  /** Visitante y unidad que muestra la tarjeta "✓ Pase válido". */
  async validDetails(): Promise<{ visitor: string; unit: string }> {
    await expect(this.okHeading).toBeVisible();
    const card = this.page.locator('.result-ok');
    const value = async (label: string) =>
      ((await card.locator('.kv').filter({ has: this.page.getByText(label, { exact: true }) }).locator('b').textContent()) ?? '').trim();
    return { visitor: await value('Visitante'), unit: await value('Unidad') };
  }

  /** Desde "✓ Pase válido": "Registrar ingreso" y confirmar en la pantalla de movimiento. */
  async registerEntry() {
    await this.page.locator('.result-ok').getByRole('button', { name: 'Registrar ingreso' }).click();
    await expect(this.page.getByRole('heading', { name: 'Registrar ingreso / salida' })).toBeVisible();
    await this.page.getByRole('button', { name: 'Registrar ingreso' }).click();
    await expect(this.page.getByText(/Ingreso registrado correctamente/)).toBeVisible();
  }
}

/** Historial de accesos del guardia (bitácora del conjunto). */
export class HistoryPage {
  readonly page: Page;
  constructor(page: Page) {
    this.page = page;
  }

  /** Fila de la bitácora de este visitante; reabre el Historial hasta que aparezca. */
  async rowFor(visitor: string, movement: 'Ingreso' | 'Intento'): Promise<Locator> {
    const row = this.page.locator('tbody tr').filter({ has: this.page.getByRole('cell', { name: visitor, exact: true }) })
      .filter({ has: this.page.getByRole('cell', { name: movement, exact: true }) });
    await expect(async () => {
      await this.page.getByRole('link', { name: 'Inicio' }).first().click();
      await this.page.getByRole('link', { name: 'Historial' }).first().click();
      await expect(this.page.getByRole('heading', { name: 'Historial de accesos' })).toBeVisible();
      await expect(row).toHaveCount(1, { timeout: 2_000 });
    }).toPass({ timeout: 30_000 });
    return row;
  }

  /** La fila más reciente de la bitácora con ese movimiento (la tabla va de la más nueva a la más vieja). */
  async latest(movement: 'Ingreso' | 'Intento'): Promise<Locator> {
    await this.page.getByRole('link', { name: 'Inicio' }).first().click();
    await this.page.getByRole('link', { name: 'Historial' }).first().click();
    await expect(this.page.getByRole('heading', { name: 'Historial de accesos' })).toBeVisible();
    const row = this.page.locator('tbody tr').filter({ has: this.page.getByRole('cell', { name: movement, exact: true }) }).first();
    await expect(row).toBeVisible();
    return row;
  }
}

/** Bandeja de notificaciones (campana) de quien tiene la sesión. */
export class InboxPage {
  readonly page: Page;
  constructor(page: Page) {
    this.page = page;
  }

  private item(title: string, text: string | RegExp) {
    return this.page.getByTestId('notification-item').filter({ hasText: title }).filter({ hasText: text });
  }

  /** Espera a que llegue el aviso (los avisos son asíncronos): reabre la bandeja hasta verlo. */
  async waitFor(title: string, text: string | RegExp): Promise<Locator> {
    const item = this.item(title, text);
    await expect(async () => {
      await this.page.getByRole('link', { name: 'Inicio' }).first().click();
      await this.page.getByRole('link', { name: 'Notificaciones' }).first().click();
      await expect(this.page.getByRole('heading', { name: 'Notificaciones' })).toBeVisible();
      await expect(item.first()).toBeVisible({ timeout: 2_000 });
    }).toPass();
    return item;
  }

  /** Cuántos avisos con ese título y texto hay ahora en la bandeja. */
  async count(title: string, text: string | RegExp): Promise<number> {
    await this.page.getByRole('link', { name: 'Inicio' }).first().click();
    await this.page.getByRole('link', { name: 'Notificaciones' }).first().click();
    await expect(this.page.getByRole('heading', { name: 'Notificaciones' })).toBeVisible();
    await expect(this.page.getByTestId('notification-item').first().or(this.page.locator('.empty'))).toBeVisible();
    return this.item(title, text).count();
  }
}

/** HH:MM en la zona del navegador de las pruebas (America/Bogota), no en la de la máquina. */
const hm = (d: Date) =>
  new Intl.DateTimeFormat('en-GB', { timeZone: 'America/Bogota', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' }).format(d);

/** Residente: crea un pase QR con una ventana de horas elegida (hoy) y lee su estado. */
export class ResidentWindowPage {
  readonly page: Page;
  constructor(page: Page) {
    this.page = page;
  }

  /**
   * Crea un QR para hoy de `from` a `until` (horas del navegador, America/Bogota)
   * y devuelve su código. El formulario trabaja en minutos.
   */
  async createQrPassWithWindow(visitorName: string, from: Date, until: Date): Promise<string> {
    await this.page.getByRole('link', { name: 'Accesos' }).first().click();
    await this.page.getByRole('link', { name: /Nueva autorización/ }).click();
    await expect(this.page.getByRole('heading', { name: 'Nueva autorización' })).toBeVisible();
    await this.page.getByPlaceholder('Juan Pérez').fill(visitorName);
    const field = (label: string) =>
      this.page.locator('.field').filter({ has: this.page.locator('label', { hasText: new RegExp(`^${label}$`) }) }).locator('input');
    await field('Hora inicio').fill(hm(from));
    await field('Hora fin').fill(hm(until));
    await this.page.getByRole('button', { name: 'Generar pase' }).click();
    await expect(this.page.getByRole('heading', { name: 'Pase de acceso' })).toBeVisible();
    const text = (await this.page.locator('.code').first().textContent()) ?? '';
    return text.replace(/^(Código|Documento):\s*/, '').trim();
  }

  /** Reabre el pase desde "Accesos" hasta que su estado sea `status` (el estado depende del reloj). */
  async waitForStatus(visitorName: string, tab: 'Activas' | 'Próximas' | 'Vencidas' | 'Usadas', status: RegExp) {
    await expect(async () => {
      await this.page.getByRole('link', { name: 'Inicio' }).first().click();
      await this.page.getByRole('link', { name: 'Accesos' }).first().click();
      await this.page.getByRole('tab', { name: new RegExp(`^${tab}`) }).click();
      await this.page.getByText(visitorName, { exact: true }).click({ timeout: 2_000 });
      await expect(this.page.getByText(status).first()).toBeVisible({ timeout: 2_000 });
    }).toPass({ timeout: 150_000 });
  }

  /** Campo del formulario "Nueva autorización" por su etiqueta. */
  private input(label: string): Locator {
    return this.page.locator('.field').filter({ has: this.page.locator('label', { hasText: new RegExp(`^${label}$`) }) }).locator('input');
  }

  /**
   * F3: llena una preautorización "Por documento" sin enviarla. `day` es AAAA-MM-DD
   * (hoy si no se da); `from` y `until` son instantes (se escriben en hora de Bogotá)
   * o HH:MM. Lo que no se da queda con el valor por defecto del formulario.
   */
  async fillPreAuthWithWindow(f: { visitorName: string; document: string; day?: string; from?: Date | string; until?: Date | string }) {
    await this.page.getByRole('link', { name: 'Accesos' }).first().click();
    await this.page.getByRole('link', { name: /Nueva autorización/ }).click();
    await expect(this.page.getByRole('heading', { name: 'Nueva autorización' })).toBeVisible();
    await this.page.getByRole('radio', { name: 'Por documento' }).click();
    await this.page.getByPlaceholder('Juan Pérez').fill(f.visitorName);
    await this.page.getByPlaceholder('1.020.345.678').fill(f.document);
    const time = (t: Date | string) => (typeof t === 'string' ? t : hm(t));
    if (f.day) await this.input('Fecha').fill(f.day);
    if (f.from) await this.input('Hora inicio').fill(time(f.from));
    if (f.until) await this.input('Hora fin').fill(time(f.until));
  }

  /**
   * F3: pulsa "Autorizar visitante" y espera lo que se vea primero: la página del
   * pase (devuelve el documento y la ventana que muestra) o los mensajes de error.
   */
  async submitPreAuth(): Promise<{ created: true; document: string; window: string } | { created: false; errors: string[] }> {
    await this.page.getByRole('button', { name: 'Autorizar visitante' }).click();
    const pass = this.page.getByRole('heading', { name: 'Pase de acceso' });
    const errors = this.page.locator('.field .err, .alert.red');
    await expect(pass.or(errors.first())).toBeVisible();
    if (await pass.isVisible()) {
      const code = (await this.page.locator('.code').first().textContent()) ?? '';
      const window = (await this.page.locator('.kv b').filter({ hasText: '–' }).first().textContent()) ?? '';
      return { created: true, document: code.replace(/^Documento:\s*/, '').trim(), window: window.trim() };
    }
    return { created: false, errors: (await errors.allTextContents()).map((e) => e.trim()) };
  }

  /** Pestaña de la lista "Accesos" en la que aparece el pase. */
  async tabOf(visitorName: string): Promise<string | null> {
    for (const tab of ['Activas', 'Próximas', 'Usadas', 'Vencidas'] as const) {
      await this.page.getByRole('link', { name: 'Accesos' }).first().click();
      await this.page.getByRole('tab', { name: new RegExp(`^${tab}`) }).click();
      if (await this.page.getByText(visitorName, { exact: true }).count()) return tab;
    }
    return null;
  }
}

/**
 * El API del gateway, para lo que la UI no permite intentar: que un residente
 * valide un pase. Entra por el mismo borde que el front (/api/v1).
 */
export async function apiValidateAs(
  request: APIRequestContext,
  email: string,
  password: string,
  body: Record<string, string>,
): Promise<{ status: number; json: { success: boolean; data?: { valid: boolean; reason?: string }; error?: { code: string } } }> {
  const login = await request.post('/api/v1/auth/login', { data: { email, password } });
  expect(login.status()).toBe(200);
  const token = (await login.json()).tokens.access_token as string;
  const auth = { Authorization: `Bearer ${token}` };
  const me = await request.get('/api/v1/me/memberships', { headers: auth });
  const complexId = (await me.json()).data.memberships[0].complex_id as string;
  const res = await request.post('/api/v1/access-grants/validate', {
    headers: { ...auth, 'X-Complex-ID': complexId },
    data: body,
  });
  return { status: res.status(), json: await res.json() };
}
