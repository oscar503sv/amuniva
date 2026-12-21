import { randomUUID } from "node:crypto";
import { test, expect } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";

const origin = "http://localhost:18502";
test.use({
  baseURL: origin,
  locale: "es-SV",
  launchOptions: { executablePath: process.env.CHROMIUM_PATH },
});

test("login, accounts, back and a personal transaction under Caddy CSP", async ({
  page,
  request,
}) => {
  const errors = [];
  page.on("console", (msg) => {
    if (msg.type() === "error")
      errors.push("console error: " + msg.location().url.split("?")[0]);
  });
  page.on("pageerror", (e) => errors.push(e.name));
  await page.exposeFunction("reportPolicyViolation", (directive) =>
    errors.push("CSP " + directive),
  );
  await page.addInitScript(() =>
    document.addEventListener("securitypolicyviolation", (e) =>
      window.reportPolicyViolation(e.effectiveDirective),
    ),
  );
  async function audit(screen) {
    await page.evaluate(async () => {
      await document.fonts.ready;
      await Promise.allSettled(
        document
          .getAnimations()
          .filter((a) => Number.isFinite(a.effect?.getComputedTiming().endTime))
          .map((a) => a.finished),
      );
    });
    const { violations } = await new AxeBuilder({ page }).analyze();
    const serious = violations
      .filter((v) => ["serious", "critical"].includes(v.impact))
      .map((v) => ({
        id: v.id,
        targets: v.nodes.map((n) => [n.target, n.failureSummary]),
      }));
    expect.soft(serious, screen).toEqual([]);
    expect.soft(errors, screen).toEqual([]);
  }
  const email = randomUUID() + "@example.test";
  const password = randomUUID();
  const registration = await request.post("/api/v1/auth/register", {
    headers: { Origin: origin, "Sec-Fetch-Site": "same-origin" },
    data: { email, password },
  });
  expect(registration.status()).toBe(202);
  const response = await page.goto("/login");
  const policy = response.headers()["content-security-policy"];
  expect(policy).toContain("script-src 'self'");
  expect(policy).toContain("style-src 'self'");
  expect(policy).not.toMatch(/unsafe-inline|unsafe-eval/);
  const button = (name) => page.getByRole("button", { name, exact: true });
  const link = (name) => page.getByRole("link", { name, exact: true });
  await page.locator('input[name="email"]').fill(email);
  await page.locator('input[name="password"]').fill(password);
  await audit("login");
  await button("Iniciar sesión").click();
  await expect(page).toHaveURL(/\/app\/?$/);
  await expect(
    page.getByRole("heading", { name: "Mi espacio personal" }),
  ).toBeVisible();
  await audit("Inicio");
  await page
    .getByRole("navigation")
    .getByRole("link", { name: "Cuentas", exact: true })
    .click();
  await button("Crear cuenta").click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Nombre", { exact: true }).fill("Caja");
  await dialog.getByLabel("Saldo inicial (USD)", { exact: true }).fill("30");
  await dialog.getByRole("button", { name: "Crear cuenta" }).click();
  await expect(dialog).toBeHidden();
  const account = page.getByRole("link", { name: /Caja/ });
  await expect(account).toBeVisible();
  await audit("Cuentas");
  await account.click();
  await expect(page.getByRole("heading", { name: "Caja" })).toBeVisible();
  await audit("Detalle");
  await link("Volver a Cuentas").click();
  await expect(account).toBeVisible();
  await account.click();
  await page.locator('a[href^="/app/movements/new?accountId="]').click();
  await expect(page.getByLabel("Cuenta", { exact: true })).toHaveValue(/.+/);
  await page.getByLabel("Importe", { exact: true }).fill("1.25");
  await audit("Movimiento");
  const saved = page.waitForResponse(
    (r) => r.request().method() === "POST" && r.url().endsWith("/transactions"),
  );
  await button("Guardar movimiento").click();
  expect((await saved).status()).toBe(201);
  await expect(
    page.getByText("Movimiento registrado.", { exact: true }),
  ).toBeVisible();
  await audit("Confirmación");
  await link("Actividad").click();
  const expense = page.getByRole("button", { name: /Gasto.*Caja.*1\.25/ });
  await expect(expense).toBeVisible();
  await audit("Actividad");
  await expense.click();
  await expect(
    dialog.getByRole("heading", { name: /Gasto.*1\.25/ }),
  ).toBeVisible();
  await audit("Detalle de movimiento");
  await page.keyboard.press("Escape");
  await expect(expense).toBeFocused();
  const menu = page.getByLabel(/Menú de cuenta/);
  await menu.press("Enter");
  await expect(
    page.locator('aside a[href="/app/settings/profile"]'),
  ).toHaveCount(1);
  await expect(link("Perfil y preferencias")).toBeVisible();
  await audit("Menú de cuenta");
  await page.keyboard.press("Escape");
  await expect(menu).toBeFocused();
  expect(errors).toEqual([]);
});
