import { randomUUID } from "node:crypto";
import { test, expect } from "@playwright/test";
import { audit, mailToken, origin, send } from "./household-helpers.mjs";

test.use({
  baseURL: origin,
  locale: "es-SV",
  launchOptions: { executablePath: process.env.CHROMIUM_PATH },
});
test("account deletion signs out every device and prevents login", async ({
  page,
  context,
}) => {
  const email = randomUUID() + "@example.test";
  const password = randomUUID();
  const credentials = { email, password };
  await send(page, "auth/register", credentials, 202);
  await send(page, "auth/login", credentials, 204);
  const otherTab = await context.newPage();
  await otherTab.goto("/app/settings/profile");
  await expect(
    otherTab.getByRole("button", { name: "Eliminar mi cuenta" }),
  ).toBeVisible();
  await page.goto("/app/settings/profile");
  await page.getByRole("button", { name: "Eliminar mi cuenta" }).click();
  const form = page.locator(".deletion-panel");
  await expect(form.getByText(/Exportar mis datos/)).toBeVisible();
  await audit(page, "deletion confirmation");
  await form.locator('[name="currentPassword"]').fill(password);
  await form.getByRole("checkbox").check();
  await form.getByRole("button", { name: "Programar eliminación" }).click();
  await expect(
    page.getByRole("heading", { name: "Cuenta programada para eliminación" }),
  ).toBeVisible();
  await expect(otherTab).toHaveURL(origin + "/login");
  expect(
    (await context.cookies()).some((c) => c.name === "__Host-amuniva_session"),
  ).toBe(false);
  await audit(page, "scheduled deletion");
  expect((await page.request.get("/api/v1/me/profile")).status()).toBe(401);
  await send(page, "auth/login", credentials, 401);
  await mailToken(email, /(30 días)/);
  await page.goto("/app");
  await expect(page).toHaveURL(origin + "/login");
});
