import { expect, type Locator, type Page } from '@playwright/test';

/**
 * Lo que hace el residente: crear pases, revocarlos y ver su estado.
 * La sesión vive en memoria, así que se navega con el menú (sin recargar).
 */
export class ResidentPages {
  private readonly page: Page;
  constructor(page: Page) {
    this.page = page;
  }

  private async openNewAuthorization() {
    await this.page.getByRole('link', { name: 'Accesos' }).first().click();
    await this.page.getByRole('link', { name: /Nueva autorización/ }).click();
    await expect(this.page.getByRole('heading', { name: 'Nueva autorización' })).toBeVisible();
  }

  private async passCode(): Promise<string> {
    await expect(this.page.getByRole('heading', { name: 'Pase de acceso' })).toBeVisible();
    const text = (await this.page.locator('.code').first().textContent()) ?? '';
    return text.replace(/^(Código|Documento):\s*/, '').trim();
  }

  /** Crea un pase QR con la ventana por defecto (desde ahora) y devuelve su código. */
  async createQrPass(visitorName: string): Promise<string> {
    await this.openNewAuthorization();
    await this.page.getByPlaceholder('Juan Pérez').fill(visitorName);
    await this.page.getByRole('button', { name: 'Generar pase' }).click();
    return this.passCode();
  }

  /** Crea una preautorización por documento y devuelve el documento. */
  async createPreAuth(visitorName: string, document: string): Promise<string> {
    await this.openNewAuthorization();
    await this.page.getByRole('radio', { name: 'Por documento' }).click();
    await this.page.getByPlaceholder('Juan Pérez').fill(visitorName);
    await this.page.getByPlaceholder('1.020.345.678').fill(document);
    await this.page.getByRole('button', { name: 'Autorizar visitante' }).click();
    return this.passCode();
  }

  /** En la página del pase abierto: pide revocar y deja lista la confirmación. */
  async prepareRevoke(): Promise<Locator> {
    await this.page.getByRole('button', { name: 'Revocar' }).click();
    return this.page.getByRole('button', { name: 'Sí, revocar' });
  }

  /** Resultado de la revocación: 'revocado' si el pase quedó revocado, o el mensaje de error. */
  async revokeOutcome(): Promise<{ revoked: boolean; message: string }> {
    const revoked = this.page.getByText('✕ Revocada');
    const error = this.page.locator('.err, .alert.red, [role="alert"]').filter({ hasNotText: '¿Revocar este pase?' });
    await expect(revoked.or(error).first()).toBeVisible();
    if (await revoked.isVisible()) return { revoked: true, message: '' };
    return { revoked: false, message: ((await error.first().textContent()) ?? '').trim() };
  }

  /** Abre un pase de la unidad desde la lista y devuelve lo que muestra: código y estado. */
  async openPass(visitorName: string, tab: 'Activas' | 'Usadas' = 'Activas'): Promise<{ code: string; status: string }> {
    await this.listTab(tab);
    await this.page.getByText(visitorName, { exact: true }).click();
    const code = await this.passCode();
    const badge = this.page.getByText(/^(✓ Activa|Usada|✕ Revocada|Vencida|▲ Pendiente)$/).first();
    await expect(badge).toBeVisible();
    return { code, status: ((await badge.textContent()) ?? '').trim() };
  }

  /** Abre la lista de autorizaciones en una pestaña ("Activas", "Usadas"…) y devuelve sus nombres visibles. */
  async listTab(tab: 'Activas' | 'Usadas' | 'Vencidas'): Promise<Locator> {
    await this.page.getByRole('link', { name: 'Accesos' }).first().click();
    await this.page.getByRole('tab', { name: new RegExp(`^${tab}`) }).click();
    return this.page.locator('main');
  }
}
