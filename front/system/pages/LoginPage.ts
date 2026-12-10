import { expect, type Page } from '@playwright/test';

/** Inicio de sesión real (correo y contraseña) y, si hace falta, elección del conjunto. */
export class LoginPage {
  private readonly page: Page;
  constructor(page: Page) {
    this.page = page;
  }

  async signIn(email: string, password: string, complexName?: string) {
    await this.page.goto('/login');
    await this.page.getByLabel('Correo electrónico').fill(email);
    await this.page.getByLabel('Contraseña', { exact: true }).fill(password);
    await this.page.getByRole('button', { name: /iniciar sesión/i }).click();
    if (complexName) {
      await this.page.getByRole('radio', { name: new RegExp(complexName) }).click();
      await this.page.getByRole('button', { name: /continuar/i }).click();
    }
    // Condición observable: la app ya muestra su menú.
    await expect(this.page.getByRole('link', { name: 'Inicio' }).first()).toBeVisible();
  }
}
