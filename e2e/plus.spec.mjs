import { test, expect } from "@playwright/test";
import { randomUUID } from "node:crypto";
import { origin, audit, get } from "./household-helpers.mjs";

test.use({
  baseURL: origin,
  storageState: process.env.AMUNIVA_E2E_PLUS_STATE,
  viewport: { width: 375, height: 812 },
  launchOptions: { executablePath: process.env.CHROMIUM_PATH },
});

test("Plus confirms independent purchases by signed return and webhook through Caddy", async ({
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

  // A different purchase is confirmed solely by a signed POST through Caddy.
  const checkout = await page.request.post("/api/v1/me/plus/checkout", {
    headers: {
      Origin: origin,
      "Sec-Fetch-Site": "same-origin",
      "Idempotency-Key": randomUUID(),
    },
    data: { term: "MONTH" },
  });
  expect(checkout.status()).toBe(200);
  const { url } = await checkout.json();
  expect(new URL(url).origin).toBe("http://localhost:24729");
  const { raw, signature } = await (
    await page.request.get(url + "?webhook=1")
  ).json();
  const notify = (data) =>
    page.request.post("/api/v1/billing/wompi/webhook", {
      headers: { "Content-Type": "application/json", wompi_hash: signature },
      data,
    });
  expect((await notify(raw + " ")).status()).toBe(400);
  expect((await notify(raw)).status()).toBe(202);
  await expect
    .poll(async () => (await get(page, "me/plus")).history.map((p) => p.state))
    .toEqual(["PAID", "PAID"]);
});
