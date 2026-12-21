import { test, expect } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";
import { authenticator } from "./authenticator.mjs";

const origin = process.env.CONSOLE_ORIGIN;
if (!/^http:\/\/console\.localhost:\d+$/.test(origin))
  throw new Error("Local console fixture required");
test.use({
  baseURL: origin,
  locale: "en",
  launchOptions: { executablePath: process.env.CHROMIUM_PATH },
});

test("console enrollment, access management, audit and logout", async ({
  page,
}) => {
  const errors = [];
  page.on("pageerror", (err) => errors.push(err.name));
  page.on("console", (msg) => {
    if (msg.type() === "error" && !msg.text().includes("401"))
      errors.push(msg.type());
  });
  const response = await page.goto("/");
  expect(response.headers()["content-security-policy"]).toContain(
    "default-src 'none'",
  );
  async function check() {
    const { violations } = await new AxeBuilder({ page }).analyze();
    expect(
      violations
        .filter((v) => ["critical", "serious"].includes(v.impact))
        .map((v) => v.id),
    ).toEqual([]);
    expect(errors).toEqual([]);
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    ).toBe(true);
  }
  await expect(page.getByLabel("Email address")).toBeVisible();
  await check();
  await page.getByLabel("Email address").fill("admin-console@example.test");
  await page
    .getByLabel("Password", { exact: true })
    .fill(process.env.AMUNIVA_E2E_CONSOLE_PASSWORD);
  await page.getByRole("button", { name: "Continue" }).click();
  const secret = await page.locator("code").textContent();
  await check();
  await page.getByLabel("Authenticator code").fill(authenticator(secret));
  await page.getByRole("button", { name: "Verify" }).click();
  await expect(page.locator(".codes code")).toHaveCount(10);
  await check();
  await page.getByText("I’ve saved my codes").click();
  await expect(page.getByText("Owner", { exact: true })).toBeVisible();
  await page.getByRole("link", { name: "Manage roles" }).click();
  const target = "viewer-console@example.test";
  await page.getByLabel("Account’s verified email").fill(target);
  await page.getByRole("button", { name: "Assign role" }).click();
  await expect(page.getByText(target)).toBeVisible();
  await check();
  await page.getByRole("button", { name: "Revoke " + target }).click();
  await page.getByRole("button", { name: "Confirm revocation" }).click();
  await expect(page.getByText(target)).toHaveCount(0);
  await page.getByRole("link", { name: "Audit log" }).click();
  await expect(page.getByText("First Owner")).toBeVisible();
  await expect(page.getByText(/Revocation/)).toBeVisible();
  await check();
  await page.setViewportSize({ width: 390, height: 844 });
  await check();
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByLabel("Email address")).toBeVisible();
});
