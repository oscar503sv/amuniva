import { test, expect } from "@playwright/test";
import { origin, audit } from "./household-helpers.mjs";

test.use({
  baseURL: origin,
  storageState: process.env.AMUNIVA_E2E_PLUS_STATE,
  viewport: { width: 375, height: 812 },
  launchOptions: { executablePath: process.env.CHROMIUM_PATH },
});

test("Plus uses one hosted checkout and a signed return without a webhook", async ({
  page,
}) => {
  await page.goto("/app/settings/profile");
  await page.getByRole("link", { name: "Amuniva Plus" }).first().click();
  await expect(page.getByText("No se renueva solo")).toBeVisible();
  await page.getByRole("radio", { name: /12 meses/ }).check();
  await page.getByRole("button", { name: "Continuar a Wompi" }).click();
  await expect(page.getByText(/Pago confirmado/)).toBeVisible();
  await expect(page).toHaveURL(origin + "/app/plus");
  await expect(page.getByText("Plan actual · Plus")).toBeVisible();
  await expect(page.locator(".plus-page li")).toHaveCount(1);
  await audit(page, "Plus");
});
