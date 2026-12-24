import { test, expect } from "@playwright/test";
import {
  audit,
  get,
  mailToken,
  member,
  origin,
  pauseHouseholdAnimations,
  waitForAnimations,
  send,
} from "./household-helpers.mjs";

test.use({
  baseURL: origin,
  locale: "es-SV",
  launchOptions: { executablePath: process.env.CHROMIUM_PATH },
});

const button = (scope, name) =>
  scope.getByRole("button", { name, exact: true });
async function submit(page, name) {
  const dialog = page.getByRole("dialog");
  await audit(page, name + " (animación)", true);
  await waitForAnimations(page);
  await expect(dialog).toHaveCSS("opacity", "1");
  if (name === "Registrar gasto") await captureEvent(page, "registro");
  await button(dialog, name).click();
  await expect(dialog).toBeHidden();
}

async function prepare(page, displayName) {
  await pauseHouseholdAnimations(page);
  const user = await member(page);
  const profile = await page.request.patch("/api/v1/me/profile", {
    headers: { Origin: origin, "Sec-Fetch-Site": "same-origin" },
    data: { displayName },
  });
  expect(profile.status()).toBe(200);
  const account = await send(page, "spaces/" + user.space + "/accounts", {
    type: "BANK",
    name: "Banco",
    openingBalance: "10000",
  });
  return { ...user, accountId: account.id };
}

test("two members share an expense, settle their balance and leave", async ({
  page,
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: origin,
    locale: "es-SV",
  });
  const partner = await context.newPage();
  const errors = [];
  try {
    for (const actor of [page, partner]) {
      actor.on("pageerror", (error) => errors.push(error.name));
      actor.on("console", (message) => {
        if (message.type() === "error") errors.push("console error");
      });
    }
    const [payer, participant] = await Promise.all([
      prepare(page, "Ana"),
      prepare(partner, "Luis"),
    ]);
    const dialog = page.getByRole("dialog");
    const otherDialog = partner.getByRole("dialog");
    await page.goto("/app/household");
    await button(page, "Crear hogar").click();
    await dialog.getByLabel("Nombre del hogar").fill("Casa compartida");
    await submit(page, "Crear hogar");
    await expect(button(page, "Invitar por correo")).toBeVisible();
    await audit(page, "Hogar");
    const home = (await get(page, "spaces")).find(
      (space) => space.kind === "HOUSEHOLD",
    );
    await button(page, "Invitar por correo").click();
    await dialog.getByLabel("Correo electrónico").fill(participant.email);
    await submit(page, "Invitar por correo");
    const token = await mailToken(
      participant.email,
      /household-invitations\?lang=es#token=([A-Za-z0-9_-]+)/,
    );
    await partner.goto("/household-invitations?lang=es#token=" + token);
    await expect(button(partner, "Aceptar invitación")).toBeVisible();
    await audit(partner, "Invitación");
    await button(partner, "Aceptar invitación").click();
    await expect(partner.getByText("Te uniste al hogar.")).toBeVisible();

    await page.goto("/app/household/budgets");
    await page.getByRole("link", { name: "Eventos y proyectos" }).click();
    await button(page, "Crear presupuesto").click();
    await dialog
      .getByLabel("Nombre", { exact: true })
      .fill("Fin de semana en la playa");
    await dialog.getByLabel("Fecha de inicio").fill("2027-03-07");
    await dialog.getByLabel("Fecha de fin").fill("2027-03-07");
    await dialog.getByLabel("Objetivo", { exact: true }).fill("180");
    await submit(page, "Crear presupuesto");
    await expect(page.locator(".event-summary time")).toHaveCount(1);
    const eventURL = page.url();
    await page.goto("/app/household/expenses");
    await button(page, "Registrar gasto").click();
    await dialog.getByLabel("Descripción").fill("Cena compartida");
    await dialog.getByLabel("Importe (USD)").fill("20");
    await dialog.getByLabel("Cuenta o tarjeta").selectOption(payer.accountId);
    await dialog.getByLabel("Categoría propia").selectOption(payer.categoryId);
    await dialog
      .getByLabel("Evento o proyecto (opcional)")
      .selectOption({ label: "Fin de semana en la playa" });
    await submit(page, "Registrar gasto");
    await expect(page.getByText("Cena compartida")).toBeVisible();
    await audit(page, "Gastos", true);

    await partner.goto(eventURL);
    const row = partner.locator(".event-row");
    await expect(row).toContainText("Pagó Ana");
    await expect(partner.locator(".event-values")).toContainText("160.00");
    await captureEvent(partner, "detalle");
    await button(partner, "Quitar").click();
    await expect(
      partner.getByRole("heading", { name: "Gastos asignados" }),
    ).toBeFocused();
    await button(partner, "Agregar gastos").click();
    await audit(partner, "Gastos disponibles", true);
    await button(otherDialog, "Asignar").click();
    await expect(otherDialog.getByRole("heading")).toBeFocused();
    await partner.keyboard.press("Escape");
    await expect(row).toContainText("Cena compartida");
    await partner.locator(".page-header .back-link").click();
    await expect(
      partner.getByRole("link", { name: "Fin de semana en la playa" }),
    ).toBeVisible();
    await captureEvent(partner, "lista");

    await partner.goto("/app/household/inbox");
    await expect(button(partner, "Aceptar mi parte")).toBeVisible();
    await audit(partner, "Bandeja", true);
    await button(partner, "Aceptar mi parte").click();
    await otherDialog
      .getByLabel("Categoría propia")
      .selectOption(participant.categoryId);
    await submit(partner, "Aceptar mi parte");

    await partner.goto("/app/household/balances");
    await expect(partner.getByText(/Le debes .*10\.00 a/)).toBeVisible();
    await audit(partner, "Saldo deudor", true);
    await button(partner, "Registrar pago").click();
    await otherDialog
      .getByLabel("Tu cuenta")
      .selectOption(participant.accountId);
    await submit(partner, "Registrar pago");
    await expect(button(partner, "Cancelar pago")).toBeVisible();
    await page.goto("/app/household/balances");
    await expect(page.getByText(/te debe .*10\.00/)).toBeVisible();
    await audit(page, "Saldo acreedor", true);
    await button(page, "Confirmar pago").click();
    await dialog.getByLabel("Tu cuenta").selectOption(payer.accountId);
    await submit(page, "Confirmar pago");
    await expect(page.getByText("Están a mano")).toBeVisible();
    await partner.reload();
    await expect(partner.getByText("Están a mano")).toBeVisible();

    await sharedGoal(page, partner, payer, participant, home.id);
    await partner.goto("/app/household");
    await button(partner, "Salir del hogar").click();
    await submit(partner, "Salir del hogar");
    await expect(partner).toHaveURL(/\/app\/?$/);
    expect(
      (
        await partner.request.get("/api/v1/spaces/" + home.id + "/members")
      ).status(),
    ).toBe(404);
    expect(errors).toEqual([]);
  } finally {
    await context.close();
  }
});

async function captureEvent(page, state) {
  const viewport = page.viewportSize();
  const dir = process.env.AMUNIVA_EVENT_SCREENSHOTS;
  for (const width of [1440, 360]) {
    await page.setViewportSize({
      width,
      height: state === "registro" ? 1200 : 940,
    });
    await waitForAnimations(page);
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth),
    ).toBeLessThanOrEqual(width);
    if (width === 360) await audit(page, "Evento del hogar · " + state);
    if (dir)
      await page.screenshot({
        path: dir + "/" + state + "-" + width + ".png",
        fullPage: state !== "registro",
      });
  }
  await page.setViewportSize(viewport);
}

async function captureGoals(page, state) {
  for (const width of [320, 390, 1440]) {
    await page.setViewportSize({
      width,
      height: state === "preview" ? 1120 : 940,
    });
    await page.evaluate(() => document.fonts.ready);
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth),
    ).toBeLessThanOrEqual(width);
    if (width !== 320 && process.env.AMUNIVA_GOAL_SCREENSHOTS) {
      await page.evaluate(() =>
        window.scrollTo({ top: 0, behavior: "instant" }),
      );
      await page.screenshot({
        path:
          process.env.AMUNIVA_GOAL_SCREENSHOTS +
          "/" +
          state +
          "-" +
          width +
          ".png",
        fullPage: state !== "preview",
      });
    }
  }
}

// Reuse the two authenticated contexts and their settled household.
async function sharedGoal(page, partner, payer, participant, home) {
  const open = async (actor) => {
    await actor.goto("/app/household");
    await actor.getByRole("link", { name: "Ver todas las metas" }).click();
    await expect(
      actor.getByRole("heading", { level: 1, name: "Metas del hogar" }),
    ).toBeVisible();
  };
  await open(page);
  await expect(
    page.getByText("Todavía no hay metas compartidas"),
  ).toBeVisible();
  await captureGoals(page, "empty");
  await button(page, "Crear meta").click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Nombre de la meta").fill("Viaje en familia");
  await dialog.getByLabel("Importe objetivo (USD)").fill("1000");
  const nextYear = new Date().getUTCFullYear() + 1;
  await dialog.locator('[name="date"]').fill(nextYear + "-12-24");
  await submit(page, "Crear meta");
  for (const [actor, member, amount] of [
    [page, payer, "600"],
    [partner, participant, "400"],
  ]) {
    if (actor === partner) await open(actor);
    await button(actor, "Aportar").click();
    const form = actor.getByRole("dialog");
    await form
      .getByLabel("Cuenta", { exact: true })
      .selectOption(member.accountId);
    await form.getByLabel("Importe (USD)").fill(amount);
    await submit(actor, "Aportar");
    await button(actor, "Más acciones").press("Enter");
    await expect(
      actor.getByRole("menuitem", { name: "Retirar" }),
    ).toBeFocused();
    await actor.keyboard.press("Escape");
    await expect(button(actor, "Más acciones")).toBeFocused();
  }
  await open(page);
  await expect(page.locator(".home-goal")).toContainText("400.00");
  await expect(page.getByText("Lograda")).toBeVisible();
  await button(page, "Usar dinero").click();
  await dialog.getByLabel("Cuenta o tarjeta").selectOption(payer.accountId);
  await dialog.getByLabel("Categoría propia").selectOption(payer.categoryId);
  await dialog.getByLabel("Importe (USD)").fill("1000");
  const preview = dialog.locator(".home-use-preview");
  await expect(preview).toContainText("600.00");
  await expect(preview).toContainText("400.00");
  await captureGoals(page, "preview");
  await submit(page, "Usar dinero");
  await expect(page.getByText(/Gasto compartido registrado/)).toBeVisible();
  const account = async (actor, member) =>
    get(actor, "spaces/" + member.space + "/accounts/" + member.accountId);
  expect((await account(page, payer)).earmarked).toBe("0.00");
  expect((await account(partner, participant)).earmarked).toBe("400.00");
  const goals = "spaces/" + home + "/household-goals";
  const second = await send(page, goals, {
    name: "Renovar la cocina",
    target: "1500.00",
    targetDate: nextYear + 1 + "-05-10",
  });
  for (const [actor, member, amount] of [
    [page, payer, "450"],
    [partner, participant, "300"],
  ]) {
    await send(actor, goals + "/" + second.id + "/contributions", {
      kind: "CONTRIBUTION",
      accountId: member.accountId,
      amount,
      contributionDate: "2026-01-01",
    });
  }
  await page.goto("/app/household");
  await expect(page.locator(".home-goal-summary")).toContainText(
    "Renovar la cocina",
  );
  await expect(button(page, "Hacer administrador · Luis")).toBeVisible();
  await expect(button(page, "Quitar administrador · Ana")).toHaveCount(0);
  await captureGoals(page, "overview");
  await button(page, "Hacer administrador · Luis").click();
  await submit(page, "Hacer administrador");
  await expect(button(page, "Quitar administrador · Luis")).toBeVisible();
  await expect(button(page, "Quitar administrador · Ana")).toBeVisible();
  await captureGoals(page, "members");
  await button(page, "Quitar administrador · Luis").click();
  await expect(dialog).toContainText(
    "Luis seguirá en el hogar como integrante.",
  );
  await submit(page, "Quitar administrador");
  await expect(button(page, "Hacer administrador · Luis")).toBeVisible();
  await expect(button(page, "Quitar administrador · Ana")).toHaveCount(0);
  await page
    .getByRole("link", { name: "Metas del hogar", exact: true })
    .click();
  await expect(page.locator(".home-goal")).toHaveCount(2);
  await expect(
    page
      .locator(".home-goal-name")
      .filter({ hasText: "Luis" })
      .filter({ hasText: "Pendiente de aceptación" }),
  ).toHaveCount(1);
  await captureGoals(page, "goals");
  const firstMember = page.locator(".home-goal details").first();
  await firstMember.locator("summary").press("Enter");
  await expect(firstMember.locator("time")).toBeVisible();
  await firstMember.locator("summary").press("Enter");
  await expect(firstMember.locator("time")).toBeHidden();
  await page.setViewportSize({ width: 320, height: 900 });
  await audit(page, "Metas a 320 px");
  await open(partner);
  await expect(partner.locator(".home-goal")).toHaveCount(2);
  await captureGoals(partner, "member");
  await button(partner, "Más acciones").click();
  await expect(
    partner.getByRole("menuitem", { name: "Retirar" }),
  ).toBeVisible();
  await expect(
    partner.getByRole("menuitem", { name: /Editar|Archivar/ }),
  ).toHaveCount(0);
  await partner.keyboard.press("Escape");
  await partner.goto("/app/household/inbox");
  await button(partner, "Aceptar mi parte").click();
  const form = partner.getByRole("dialog");
  await expect(form.getByText(/Al aceptar se liberan .*400.00/)).toBeVisible();
  await form
    .getByLabel("Categoría propia")
    .selectOption(participant.categoryId);
  await submit(partner, "Aceptar mi parte");
  expect((await account(partner, participant)).earmarked).toBe("300.00");
  await partner.goto("/app/household/balances");
  await expect(partner.getByText(/Le debes .*400\.00 a/)).toBeVisible();
}
