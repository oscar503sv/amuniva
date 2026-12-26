import { randomUUID } from "node:crypto";
import { test, expect } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";
import { legalVersion } from "../apps/web/src/lib/legal.ts";

import {
  origin,
  audit,
  get,
  member,
  send,
  pauseHouseholdAnimations,
} from "./household-helpers.mjs";
test.use({
  baseURL: origin,
  locale: "es-SV",
  launchOptions: { executablePath: process.env.CHROMIUM_PATH },
});

test("public uptime probes reach the API, not the SPA", async ({ request }) => {
  for (const path of ["/healthz", "/readyz"]) {
    const response = await request.get(path);
    expect(response.status()).toBe(200);
    expect(response.headers()["cache-control"]).toContain("no-store");
    expect(await response.json()).toEqual({ status: "ok" });
  }
});

test("Caddy preserves the script-free unsubscribe confirmation", async ({
  page,
}) => {
  const response = await page.goto("/email/unsubscribe");
  expect(response.status()).toBe(200);
  const csp = response.headers()["content-security-policy"];
  expect(csp).toContain("default-src 'none'");
  expect(csp).toContain("form-action 'self'");
  expect(csp).not.toContain("script-src");
  await page.getByRole("button", { name: /Confirmar baja/ }).click();
  await expect(page.getByText(/Solicitud recibida/)).toBeVisible();
});

test("registration, first steps and personal activity under Caddy CSP", async ({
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
    data: { email, password, acceptedLegalVersion: legalVersion },
  });
  expect(registration.status()).toBe(202);
  const response = await page.goto("/login");
  const policy = response.headers()["content-security-policy"];
  expect(policy).toContain("connect-src 'self';");
  expect(await page.locator('meta[name="amuniva-monitoring"]').count()).toBe(0);
  expect(policy).toContain("script-src 'self'");
  expect(policy).toContain("style-src 'self'");
  expect(policy).not.toMatch(/unsafe-inline|unsafe-eval/);
  const button = (name) => page.getByRole("button", { name, exact: true });
  const link = (name) => page.getByRole("link", { name, exact: true });
  const language = (name) =>
    page.getByRole("contentinfo").getByRole("radio", { name });
  await language("English").check();
  await expect(button("Sign in")).toBeVisible();
  await language("Español").check();
  await page.locator('input[name="email"]').fill(email);
  const passwordInput = page.locator('input[name="password"]');
  await passwordInput.fill(password);
  // Long passwords must scroll before they run under the visibility toggle.
  const padding = await passwordInput.evaluate((input) =>
    parseFloat(getComputedStyle(input).paddingInlineEnd),
  );
  const toggle = await button("Mostrar contraseña").boundingBox();
  expect(padding).toBeGreaterThanOrEqual(toggle.width);
  await audit("login");
  await button("Iniciar sesión").click();
  await expect(page).toHaveURL(/\/app\/?$/);
  await expect(
    page.getByRole("heading", { name: "Mi espacio personal" }),
  ).toBeVisible();
  const steps = page.getByRole("region", { name: "Primeros pasos" });
  const home = page.locator('.space-selector a[href="/app"]');
  async function checkSteps(action, done) {
    await expect(steps.getByText("Hecho", { exact: true })).toHaveCount(done);
    const primary = steps.locator("a.ui-button--primary");
    await expect(primary).toHaveAccessibleName(action);
    const viewport = page.viewportSize();
    for (const width of [320, 390, 1440]) {
      await page.setViewportSize({ width, height: 900 });
      await audit("Primeros pasos · " + action + " · " + width);
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth),
      ).toBeLessThanOrEqual(width);
    }
    await page.setViewportSize(viewport);
    await primary.click();
  }
  await expect(steps).toBeVisible();
  await expect(
    page.getByRole("link", { name: "Nuevo movimiento" }),
  ).toHaveCount(0);
  await expect(steps.locator('a[href*="/movements/new"]')).toHaveCount(0);
  await expect(page.locator(".overview-grid > .ui-card")).toHaveCount(1);
  await audit("Inicio");
  await checkSteps("Agregar cuenta", 0);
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
  // Reuse the same authenticated session and purchase for the event flow.
  await link("Presupuestos").click();
  await link("Eventos y proyectos").click();
  await expect(page).toHaveURL(/events=all/);
  await button("Crear presupuesto").click();
  await dialog.getByLabel("Nombre", { exact: true }).fill("Viaje");
  await dialog.getByLabel("Fecha de inicio").fill("2028-03-01");
  await dialog.getByLabel("Fecha de fin").fill("2028-03-10");
  const planned = dialog.getByLabel("Importe previsto (USD)");
  await planned.pressSequentially("a2b0$");
  await expect(planned).toHaveValue("20");
  await dialog.getByRole("button", { name: "Crear presupuesto" }).click();
  await expect(
    page.getByRole("heading", { name: "Viaje", level: 2 }),
  ).toBeVisible();
  await expect(page).toHaveURL(/events=[0-9a-f-]{36}$/);
  const eventURL = page.url();
  await link("Cuentas").click();
  await account.click();
  await page.locator('a[href^="/app/movements/new?accountId="]').click();
  await expect(page.getByLabel("Cuenta", { exact: true })).toHaveValue(/.+/);
  await link("Volver a Inicio").click();
  await checkSteps("Registrar movimiento", 1);
  const source = page.getByLabel("Cuenta", { exact: true });
  await source.selectOption({ index: 1 });
  await expect(source.locator("option:checked")).toContainText("Caja");
  await page.getByLabel("Importe", { exact: true }).fill("1.25");
  await page
    .getByLabel("Categoría", { exact: true })
    .selectOption({ label: "Comida" });
  await page
    .getByLabel("Evento o proyecto (opcional)")
    .selectOption({ label: "Viaje" });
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
  await home.click();
  await checkSteps("Crear presupuesto", 2);
  await button("Crear presupuesto").click();
  await expect(page.getByText("Presupuesto actualizado.")).toBeVisible();
  await home.click();
  await expect(
    page.getByRole("heading", { name: "Últimos movimientos" }),
  ).toBeVisible();
  await expect(page.locator(".overview-grid .ui-loading")).toHaveCount(0);
  await expect(steps).toHaveCount(0);
  await audit("Inicio con los tres pasos completos");
  await page.goto(eventURL);
  const spent = page
    .locator(".event-values div")
    .filter({ hasText: "Gastado" });
  await expect(spent).toContainText("1.25");
  const viewport = page.viewportSize();
  await page.setViewportSize({ width: 360, height: 800 });
  await audit("Eventos y proyectos");
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(360);
  await button("Quitar").click();
  await expect(spent).toContainText("0.00");
  await expect(page.getByText("Aún no has asignado gastos.")).toBeVisible();
  await button("Archivar").click();
  await expect(button("Reactivar")).toBeVisible();
  await page.setViewportSize(viewport);
  await link("Actividad").click();
  const expense = page.getByRole("button", { name: /Gasto.*Caja.*1\.25/ });
  await expect(expense).toBeVisible();
  const activePage = link("Actividad");
  await expect(activePage).toHaveAttribute("aria-current", "page");
  const activeSpace = page.locator('.space-selector [aria-current="true"]');
  const { background, ink } = await activeSpace.evaluate((node) => ({
    background: getComputedStyle(node).backgroundColor,
    ink: getComputedStyle(node).color,
  }));
  await expect(activePage).toHaveCSS("background-color", background);
  await expect(activePage).toHaveCSS("color", ink);
  await expect(activePage.locator(".ui-icon")).toHaveCSS("stroke", ink);
  await audit("Actividad");
  await expense.click();
  await expect(
    dialog.getByRole("heading", { name: /Gasto.*1\.25/ }),
  ).toBeVisible();
  await audit("Detalle de movimiento");
  await page.keyboard.press("Escape");
  await expect(expense).toBeFocused();
  for (const [name, locale] of [
    ["English", "en"],
    ["Español", "es"],
  ]) {
    const savedLocale = page.waitForResponse(
      (r) =>
        r.request().method() === "PATCH" && r.url().endsWith("/me/profile"),
    );
    await language(name).check();
    const response = await savedLocale;
    expect(response.ok()).toBe(true);
    expect((await response.json()).preferredLocale).toBe(locale);
    await expect(language(name)).toBeEnabled();
    await expect(page.locator("html")).toHaveAttribute("lang", locale);
    await expect(
      page.locator(".activity-day .ui-row").filter({ hasText: "Caja" }),
    ).toContainText(locale === "en" ? "Food" : "Comida");
  }
  const menu = page.getByRole("button", { name: /Menú de cuenta/ });
  const profile = page.getByRole("menuitem", { name: "Perfil y preferencias" });
  const logout = page.getByRole("menuitem", { name: "Cerrar sesión" });
  await menu.press("Enter");
  await expect(
    page.locator('aside a[href="/app/settings/profile"]'),
  ).toHaveCount(0);
  await expect(
    page.locator('header a[href="/app/settings/profile"]'),
  ).toHaveCount(1);
  await expect(profile).toBeFocused();
  await page.keyboard.press("ArrowDown");
  await expect(logout).toBeFocused();
  await page.keyboard.press("ArrowUp");
  await expect(profile).toBeFocused();
  await audit("Menú de cuenta");
  await page.keyboard.press("Escape");
  await expect(menu).toBeFocused();
  await menu.press("Enter");
  await expect(profile).toBeFocused();
  await page.locator(".page-header").click({ position: { x: 2, y: 2 } });
  await expect(menu).toHaveAttribute("aria-expanded", "false");
  await expect(menu).toBeFocused();
  await menu.press("Enter");
  await profile.click();
  await expect(
    page.getByRole("heading", { name: "Perfil", exact: true }),
  ).toBeVisible();
  await audit("Perfil");
  const householdEmails = page.getByRole("checkbox", {
    name: /Avisarme cuando/,
  });
  const marketingEmails = page.getByRole("checkbox", {
    name: /Quiero recibir/,
  });
  await expect(householdEmails).toBeChecked();
  await expect(marketingEmails).not.toBeChecked();
  await householdEmails.uncheck();
  await marketingEmails.check();
  await page.getByRole("radio", { name: "Búho" }).check();
  await page.getByRole("radio", { name: "Ciruela" }).check();
  await expect(
    page.getByRole("img", { name: "Vista previa del avatar" }),
  ).toHaveAttribute("data-avatar-color", "plum");
  await expect(menu.locator(".ui-avatar")).toHaveAttribute(
    "data-avatar-color",
    "green",
  );
  const savedProfile = page.waitForResponse(
    (r) => r.request().method() === "PATCH" && r.url().endsWith("/me/profile"),
  );
  await button("Guardar cambios").click();
  const patch = await savedProfile;
  expect(patch.ok()).toBe(true);
  expect(patch.request().postDataJSON()).toEqual({
    householdEmails: false,
    marketingEmails: true,
    avatarIcon: "owl",
    avatarColor: "plum",
  });
  await expect(page.getByText("Cambios guardados.")).toBeVisible();
  await expect(menu.locator(".ui-avatar")).toHaveAttribute(
    "data-avatar-color",
    "plum",
  );
  await button("Gestionar recordatorios").click();
  await expect(
    page.getByRole("dialog", { name: "Recordatorios" }),
  ).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(button("Gestionar recordatorios")).toBeFocused();
  // The request fixture has a separate cookie jar from the signed-in page.
  const secondLogin = await request.post("/api/v1/auth/login", {
    headers: { Origin: origin, "Sec-Fetch-Site": "same-origin" },
    data: { email, password },
  });
  expect(secondLogin.status()).toBe(204);
  await button("Sesiones activas").click();
  await expect(page.getByText("Esta sesión", { exact: true })).toBeVisible();
  await expect(button("Cerrar las demás sesiones")).toBeVisible();
  await audit("Sesiones activas");
  await button("Cambiar contraseña").click();
  await page.locator('input[autocomplete="current-password"]').fill(password);
  await page.locator('input[autocomplete="new-password"]').fill(randomUUID());
  await button("Guardar contraseña").click();
  await expect(page.getByText(/Contraseña actualizada/)).toBeVisible();
  expect((await request.get("/api/v1/auth/session")).status()).toBe(401);
  expect((await page.request.get("/api/v1/auth/session")).status()).toBe(200);
  await button("Cambiar correo").click();
  await expect(page.locator('input[autocomplete="email"]')).toBeVisible();
  await audit("Cambio de correo");
  await page.setViewportSize({ width: 1440, height: 480 });
  await checkSidebarScroll(page);
  await button("Colapsar barra lateral").click();
  await expect(button("Expandir barra lateral")).toBeVisible();
  await checkSidebarScroll(page);
  await page.setViewportSize({ width: 320, height: 640 });
  await menu.click();
  await expect(profile).toBeFocused();
  await audit("Menú móvil");
  await expect(logout).toBeInViewport({ ratio: 1 });
  await logout.click();
  await expect(page).toHaveURL(/\/login$/);
  await expect(button("Iniciar sesión")).toBeVisible();
  expect(errors).toEqual([]);
});

async function checkSidebarScroll(page) {
  const sidebar = page.locator("aside.sidebar");
  const menu = sidebar.locator(".sidebar-brand");
  await page.evaluate(() => window.scrollTo(0, 0));
  const height = await page.evaluate(
    () => document.documentElement.scrollHeight,
  );
  expect(height).toBeGreaterThan(page.viewportSize().height);
  expect(await sidebar.evaluate((node) => node.offsetHeight)).toBe(height);
  const before = await menu.boundingBox();
  const nav = sidebar.locator(".sidebar-nav");
  await nav.evaluate((node) => (node.scrollTop = node.scrollHeight));
  expect(await nav.evaluate((node) => node.scrollTop)).toBeGreaterThan(0);
  await page.evaluate(() =>
    window.scrollTo(0, document.documentElement.scrollHeight),
  );
  expect(await page.evaluate(() => window.scrollY)).toBeGreaterThan(0);
  await expect(menu).toBeInViewport({ ratio: 1 });
  // scrollHeight rounds to whole pixels, while sticky offsets can be fractional.
  expect(Math.abs((await menu.boundingBox()).y - before.y)).toBeLessThanOrEqual(
    0.5,
  );
}

test("household budget allocation and stale edit under Caddy CSP", async ({
  page,
}) => {
  const headers = { Origin: origin, "Sec-Fetch-Site": "same-origin" };
  const credentials = {
    headers,
    data: { email: randomUUID() + "@example.test", password: randomUUID() },
  };
  expect(
    (
      await page.request.post("/api/v1/auth/register", {
        ...credentials,
        data: { ...credentials.data, acceptedLegalVersion: legalVersion },
      })
    ).status(),
  ).toBe(202);
  expect(
    (await page.request.post("/api/v1/auth/login", credentials)).status(),
  ).toBe(204);
  const home = await page.request.post("/api/v1/households", {
    headers: { ...headers, "Idempotency-Key": randomUUID() },
    data: { name: "Casa" },
  });
  expect(home.status()).toBe(201);
  await page.goto("/app/household");
  await page
    .getByRole("main")
    .getByRole("link", { name: "Presupuesto del hogar" })
    .click();
  const button = (name) => page.getByRole("button", { name, exact: true });
  const creation = page.waitForResponse(
    (r) =>
      r.request().method() === "POST" && r.url().endsWith("/household-budgets"),
  );
  await button("Crear presupuesto").click();
  const location = (await creation).headers().location;
  expect(location).toMatch(
    /^\/api\/v1\/spaces\/[0-9a-f-]+\/household-budgets\/[0-9a-f-]+$/,
  );
  await button("Asignar categoría").click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("combobox").selectOption({ label: "Alimentación" });
  await dialog.getByLabel("Importe (USD)").fill("50.25");
  await dialog.getByRole("button", { name: "Guardar" }).click();
  await expect(
    page.getByRole("heading", { name: "Alimentación" }),
  ).toBeVisible();
  await button("Definir tope").click();
  await dialog.getByLabel("Importe (USD)").fill("120");
  const { version } = await (await page.request.get(location)).json();
  const concurrent = await page.request.patch(location, {
    headers: { ...headers, "Budget-Version": version },
    data: { totalLimit: "135.50" },
  });
  expect(concurrent.status()).toBe(204);
  await dialog.getByRole("button", { name: "Guardar" }).click();
  await expect(dialog).toBeHidden();
  await expect(
    page.getByText(/Otra persona actualizó el presupuesto/),
  ).toBeVisible();
  await expect(page.getByText(/135[.,]50/)).toHaveCount(2);
  const remove = page.locator(".budget-summary").getByRole("button", {
    name: "Eliminar presupuesto",
  });
  await expect(remove).toBeVisible();
  expect((await remove.boundingBox()).height).toBeGreaterThanOrEqual(44);
  await button("Editar tope").focus();
  await page.keyboard.press("Tab");
  await expect(remove).toBeFocused();
  await expect(remove).not.toHaveCSS("outline-style", "none");
  const { violations } = await new AxeBuilder({ page }).analyze();
  expect(
    violations
      .filter((v) => ["serious", "critical"].includes(v.impact))
      .map((v) => v.id),
  ).toEqual([]);
  await remove.click();
  await dialog.getByRole("button", { name: "Eliminar presupuesto" }).click();
  await expect(button("Crear presupuesto")).toBeVisible();
});

test("shared expense edit and reacceptance under Caddy CSP", async ({
  page,
  browser,
}) => {
  const partnerContext = await browser.newContext({ locale: "es-SV" });
  const partner = await partnerContext.newPage();
  try {
    for (const actor of [page, partner]) {
      await pauseHouseholdAnimations(actor);
    }
    const [payer, participant] = await Promise.all([
      member(page),
      member(partner),
    ]);
    const home = await send(page, "households", { name: "Casa" });
    const path = "spaces/" + home.id;
    const invite = await send(page, path + "/invitations", {
      email: participant.email,
    });
    await send(
      partner,
      "household-invitations/" + invite.id + "/accept",
      {},
      204,
    );
    const members = await get(page, path + "/members");
    const account = await send(page, "spaces/" + payer.space + "/accounts", {
      type: "BANK",
      name: "Banco",
      openingBalance: "100",
    });
    const original = await send(page, path + "/shared-expenses", {
      description: "Cena",
      expenseDate: "2026-01-01",
      totalMinor: "2000",
      payerId: members.find((m) => m.isSelf).id,
      accountId: account.id,
      categoryId: payer.categoryId,
      splitMethod: "EQUAL",
      members: members.map((m) => ({ userId: m.id })),
    });
    await send(
      partner,
      path + "/shared-expenses/" + original.id + "/commands",
      { action: "ACCEPT", categoryId: participant.categoryId },
      200,
    );
    const detail = origin + "/app/household/expenses/";
    await page.goto(detail + original.id);
    await page.getByRole("button", { name: "Editar", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: "Editar gasto" });
    await expect(dialog.getByLabel("Importe (USD)")).toHaveValue("20.00");
    await expect(dialog.getByLabel("Cuenta o tarjeta")).toHaveValue(account.id);
    await expect(dialog.getByLabel("Categoría propia")).toHaveValue(
      payer.categoryId,
    );
    await audit(page, "Edit dialog midpoint", true);
    await dialog.getByLabel("Descripción").fill("Cena familiar");
    await dialog.getByLabel("Importe (USD)").fill("30");
    const saved = page.waitForResponse(
      (r) =>
        r.url().endsWith("/replacements") && r.request().method() === "POST",
    );
    await dialog.getByRole("button", { name: "Guardar cambios" }).click();
    const response = await saved;
    expect(response.status()).toBe(201);
    const replacement = await response.json();
    await expect(page).toHaveURL(detail + replacement.id);
    await expect(
      page.getByRole("link", { name: "Ver gasto anterior" }),
    ).toBeVisible();
    await audit(page, "Replacement detail");
    await partner.goto(origin + "/app/household/inbox");
    await expect(
      partner.getByText("Gasto editado", { exact: true }),
    ).toBeVisible();
    await expect(partner.getByText("Antes", { exact: true })).toBeVisible();
    await expect(partner.getByText("Ahora", { exact: true })).toBeVisible();
    await audit(partner, "Edited expense task midpoint", true);
    await partner.getByRole("button", { name: "Aceptar nueva parte" }).click();
    const confirmation = partner.getByRole("dialog");
    await confirmation
      .getByLabel("Categoría propia")
      .selectOption(participant.categoryId);
    await audit(partner, "Reacceptance dialog midpoint", true);
    await confirmation
      .getByRole("button", { name: "Aceptar nueva parte" })
      .click();
    await expect(confirmation).toBeHidden();
    await expect(
      partner.getByText("Gasto editado", { exact: true }),
    ).toHaveCount(0);
    await partner.goto(detail + replacement.id);
    await expect(partner.getByText("Aceptada", { exact: true })).toBeVisible();
    await partner.getByRole("link", { name: "Ver gasto anterior" }).click();
    await expect(partner).toHaveURL(detail + original.id);
    await expect(
      partner.getByRole("link", { name: "Ver gasto de reemplazo" }),
    ).toBeVisible();
    expect(
      (await get(partner, path + "/shared-expenses/" + original.id)).status,
    ).toBe("VOIDED");
    const card = await send(page, "spaces/" + payer.space + "/accounts", {
      type: "CREDIT_CARD",
      name: "Tarjeta",
      openingBalance: "0",
      creditCard: { limit: "20000", statementDay: 15, paymentDueDay: 5 },
    });
    for (const width of [320, 360, 600]) {
      await page.setViewportSize({ width, height: 800 });
      await checkRemindersFit(page, width);
      await checkInstallmentsFit(page, width, card.id);
    }
  } finally {
    await partnerContext.close();
  }
});

async function checkRemindersFit(page, width) {
  await page.goto(origin + "/app");
  await page.getByRole("button", { name: /^Recordatorios/ }).click();
  const reminders = page.getByRole("dialog", { name: "Recordatorios" });
  await expect(reminders).toBeVisible();
  const box = await reminders.boundingBox();
  expect(box.x, "Recordatorios · " + width).toBeGreaterThanOrEqual(0);
  expect(box.x + box.width).toBeLessThanOrEqual(width);
  if (process.env.AMUNIVA_FIT_SCREENSHOTS) {
    await page.screenshot({
      path: `${process.env.AMUNIVA_FIT_SCREENSHOTS}/campana-${width}.png`,
    });
  }
  await audit(page, "Recordatorios · " + width);
}

async function checkInstallmentsFit(page, width, accountId) {
  await page.goto(origin + "/app/movements/new?accountId=" + accountId);
  await page.getByLabel("Importe", { exact: true }).fill("12345.67");
  await page.getByLabel("Pagar en cuotas").check();
  await page.getByLabel("Número de cuotas").fill("12");
  const schedule = page.locator(".movement-installments__scroll");
  await expect(schedule.getByRole("row")).toHaveCount(13);
  await schedule.scrollIntoViewIfNeeded();
  const [content, visible] = await schedule.evaluate((node) => [
    node.scrollWidth,
    node.clientWidth,
  ]);
  expect(content, "Calendario de cuotas · " + width).toBeLessThanOrEqual(
    visible,
  );
  if (process.env.AMUNIVA_FIT_SCREENSHOTS) {
    await page.screenshot({
      path: `${process.env.AMUNIVA_FIT_SCREENSHOTS}/cuotas-${width}.png`,
    });
  }
}
