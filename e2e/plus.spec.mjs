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
  const explore = page.getByRole("link", { name: "Conocer Amuniva Plus" });
  await expect(explore).toBeVisible();
  await audit(page, "Perfil Free");
  await explore.click();
  await expect(page.getByText("No se renueva solo")).toBeVisible();
  await expect(
    page.getByRole("row", { name: /Cuentas activas.*5.*sin límite/ }),
  ).toBeVisible();
  const monthly = page.getByRole("radio", { name: /1 mes/ });
  await expect(monthly).toBeChecked();
  await audit(page, "Plus Free");
  await monthly.press("ArrowRight");
  await expect(page.getByRole("radio", { name: /12 meses/ })).toBeChecked();
  await page.getByRole("button", { name: "Continuar a Wompi" }).click();
  await expect(page.getByText(/Pago confirmado/)).toBeVisible();
  await expect(page).toHaveURL(origin + "/app/plus");
  await expect(page.getByText("Plus activo")).toBeVisible();
  await expect(page.getByText(/Tu período pagado vence/)).toBeVisible();
  await expect(page.locator(".plus-history li")).toHaveCount(1);
  await expect(page.locator(".plus-history li")).toContainText("12 meses");
  await expect(
    page.getByRole("button", { name: "Continuar a Wompi" }),
  ).toHaveCount(0);
  await audit(page, "Plus confirmado");
  await page.goto("/app/settings/profile");
  const view = page.getByRole("link", { name: "Ver mi plan" });
  await expect(view).toBeVisible();
  await expect(explore).toHaveCount(0);
  await audit(page, "Perfil Plus");
  await view.click();
  const add = page.getByRole("button", { name: "Agregar más tiempo" });
  await expect(add).toHaveAttribute("aria-expanded", "false");
  await expect(monthly).toHaveCount(0);
  await audit(page, "Plus vigente");
  await add.click();
  await expect(monthly).toBeFocused();
  await audit(page, "Plus ampliación");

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
  expect(new URL(url).origin).toBe("http://localhost:24798");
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
