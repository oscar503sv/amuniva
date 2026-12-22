import { test, expect } from "@playwright/test";
import {
  audit,
  get,
  mailToken,
  member,
  origin,
  pauseHouseholdAnimations,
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
  await expect(dialog).toHaveCSS("opacity", "1");
  await audit(page, name + " (animación)", true);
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
      /household-invitations#token=([A-Za-z0-9_-]+)/,
    );
    await partner.goto("/household-invitations#token=" + token);
    await expect(button(partner, "Aceptar invitación")).toBeVisible();
    await audit(partner, "Invitación");
    await button(partner, "Aceptar invitación").click();
    await expect(partner.getByText("Te uniste al hogar.")).toBeVisible();

    await page.goto("/app/household/expenses");
    await button(page, "Registrar gasto").click();
    await dialog.getByLabel("Descripción").fill("Cena compartida");
    await dialog.getByLabel("Importe (USD)").fill("20");
    await dialog.getByLabel("Cuenta o tarjeta").selectOption(payer.accountId);
    await dialog.getByLabel("Categoría propia").selectOption(payer.categoryId);
    await submit(page, "Registrar gasto");
    await expect(page.getByText("Cena compartida")).toBeVisible();
    await audit(page, "Gastos", true);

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

    await sharedGoal(page, partner, payer, participant);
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

// Reuse the two authenticated contexts and their settled household.
async function sharedGoal(page, partner, payer, participant) {
  const open = async (actor) => {
    await actor.goto("/app/household");
    await button(actor, "Metas del hogar").click();
  };
  await open(page);
  await button(page, "Crear meta").click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Nombre de la meta").fill("Viaje en familia");
  await dialog.getByLabel("Importe objetivo (USD)").fill("1000");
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
    await expect(button(actor, "Retirar")).toBeVisible();
  }
  await open(page);
  await page.getByText("Aportes por integrante").click();
  await expect(page.locator(".home-goal")).toContainText("400.00");
  for (const width of [1440, 320]) {
    await page.setViewportSize({ width, height: 900 });
    await audit(page, "Metas " + width);
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth),
    ).toBeLessThanOrEqual(width);
    if (process.env.AMUNIVA_GOAL_SCREENSHOTS) {
      await page.evaluate(() =>
        window.scrollTo({ top: 0, behavior: "instant" }),
      );
      await page.screenshot({
        path: process.env.AMUNIVA_GOAL_SCREENSHOTS + "/goals-" + width + ".png",
        fullPage: true,
      });
    }
  }
  await button(page, "Pagar con la meta").click();
  await dialog.getByLabel("Cuenta o tarjeta").selectOption(payer.accountId);
  await dialog.getByLabel("Categoría propia").selectOption(payer.categoryId);
  await dialog.getByLabel("Importe (USD)").fill("1000");
  await submit(page, "Pagar con la meta");
  await expect(page.getByText(/Gasto compartido registrado/)).toBeVisible();
  const account = async (actor, member) =>
    get(actor, "spaces/" + member.space + "/accounts/" + member.accountId);
  expect((await account(page, payer)).earmarked).toBe("0.00");
  expect((await account(partner, participant)).earmarked).toBe("400.00");
  await partner.goto("/app/household/inbox");
  await button(partner, "Aceptar mi parte").click();
  const form = partner.getByRole("dialog");
  await expect(form.getByText(/Al aceptar se liberan .*400.00/)).toBeVisible();
  await form
    .getByLabel("Categoría propia")
    .selectOption(participant.categoryId);
  await submit(partner, "Aceptar mi parte");
  expect((await account(partner, participant)).earmarked).toBe("0.00");
  await partner.goto("/app/household/balances");
  await expect(partner.getByText(/Le debes .*400\.00 a/)).toBeVisible();
}
