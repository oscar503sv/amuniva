import { randomUUID } from "node:crypto";
import { test, expect } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";

const origin = process.env.AMUNIVA_E2E_ORIGIN ?? "http://localhost:18502";
if (!/^http:\/\/localhost:\d+$/.test(origin)) throw new Error("Local E2E only");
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
    (await page.request.post("/api/v1/auth/register", credentials)).status(),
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
  const { violations } = await new AxeBuilder({ page }).analyze();
  expect(
    violations
      .filter((v) => ["serious", "critical"].includes(v.impact))
      .map((v) => v.id),
  ).toEqual([]);
});

test("shared expense edit and reacceptance under Caddy CSP", async ({
  page,
  browser,
}) => {
  const mailpit = process.env.AMUNIVA_E2E_MAILPIT ?? "http://127.0.0.1:18504";
  if (!/^http:\/\/127\.0\.0\.1:\d+$/.test(mailpit))
    throw new Error("Local Mailpit only");
  const headers = { Origin: origin, "Sec-Fetch-Site": "same-origin" };
  async function send(actor, path, data, status = 201) {
    const result = await actor.request.post(origin + "/api/v1/" + path, {
      headers: { ...headers, "Idempotency-Key": randomUUID() },
      data,
    });
    expect(result.status(), path).toBe(status);
    if (status === 201) return result.json();
  }
  async function get(actor, path) {
    const response = await actor.request.get(origin + "/api/v1/" + path);
    expect(response.status(), path).toBe(200);
    return response.json();
  }
  async function member(actor) {
    const email = randomUUID() + "@example.test";
    const credentials = { email, password: randomUUID() };
    await send(actor, "auth/register", credentials, 202);
    // Use the real local outbox and SMTP delivery. Never print the verification link.
    let token;
    await expect
      .poll(async () => {
        const inbox = await (await fetch(mailpit + "/api/v1/messages")).json();
        const message = inbox.messages.find((m) =>
          m.To.some((recipient) => recipient.Address === email),
        );
        if (!message) return false;
        const mail = await (
          await fetch(mailpit + "/api/v1/message/" + message.ID)
        ).json();
        token = mail.Text.match(/verify-email#token=([A-Za-z0-9_-]+)/)?.[1];
        return !!token;
      })
      .toBe(true);
    await send(actor, "auth/email-verification/confirm", { token }, 204);
    await send(actor, "auth/login", credentials, 204);
    const space = (await get(actor, "spaces")).find(
      (s) => s.kind === "PERSONAL",
    );
    const { categories } = await get(
      actor,
      "spaces/" + space.id + "/categories?kind=EXPENSE",
    );
    return { email, space: space.id, categoryId: categories[0].id };
  }
  async function audit(actor, stage, animated) {
    if (animated) {
      await expect
        .poll(() =>
          actor.evaluate(() =>
            document.getAnimations().some((a) => a.playState === "paused"),
          ),
        )
        .toBe(true);
    }
    const { violations } = await new AxeBuilder({ page: actor }).analyze();
    expect(
      violations
        .filter(
          (v) =>
            v.id === "color-contrast" ||
            ["serious", "critical"].includes(v.impact),
        )
        .map((v) => [v.id, v.nodes.map((n) => [n.target, n.failureSummary])]),
      stage,
    ).toEqual([]);
    if (animated)
      await actor.evaluate(() =>
        document
          .getAnimations()
          .filter((a) => a.playState === "paused")
          .forEach((a) => a.finish()),
      );
  }
  const partnerContext = await browser.newContext({ locale: "es-SV" });
  const partner = await partnerContext.newPage();
  try {
    for (const actor of [page, partner]) {
      await actor.addInitScript(() => {
        document.addEventListener("animationstart", (event) => {
          if (
            !event.target.matches(
              ".shared-list > li, .ui-dialog:has(.shared-form)",
            )
          )
            return;
          for (const animation of event.target.getAnimations()) {
            if (
              !["shared-enter", "ui-dialog-enter"].includes(
                animation.animationName,
              )
            )
              continue;
            animation.pause();
            animation.currentTime = animation.effect.getTiming().duration / 2;
          }
        });
      });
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
  } finally {
    await partnerContext.close();
  }
});
