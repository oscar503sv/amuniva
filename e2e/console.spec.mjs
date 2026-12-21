import { test, expect } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";
import { send } from "./household-helpers.mjs";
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
  await send(
    page,
    "auth/login",
    { email: target, password: process.env.AMUNIVA_E2E_CONSOLE_PASSWORD },
    204,
  );
  const home = await send(page, "households", { name: "Support household" });
  await page.getByRole("link", { name: "Users" }).click();
  await page.getByLabel("Exact email or user UUID").waitFor();
  await page.reload();
  await page.getByLabel("Exact email or user UUID").fill(target);
  await page.getByRole("button", { name: "Search" }).click();
  await expect(page.getByRole("heading", { name: target })).toBeVisible();
  await check();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("button", { name: home.name }).click();
  await expect(page.getByText(home.id)).toBeVisible();
  await check();
  await page.getByRole("button", { name: /Back to user details/ }).click();
  await page.getByRole("button", { name: "Close personal sessions" }).click();
  await page.getByRole("button", { name: "Confirm action" }).click();
  await expect(
    page.getByRole("button", { name: "Close personal sessions" }),
  ).toHaveCount(0);
  await expect(page.getByText("Action completed.")).toBeVisible();
  for (const [action, status] of [
    ["Suspend account", "Suspended"],
    ["Reactivate account", "Active"],
  ]) {
    await page.getByRole("button", { name: action }).click();
    await page.getByLabel("Reason").fill("Security review");
    await check();
    await page.getByRole("button", { name: "Confirm action" }).click();
    await expect(page.getByText(status, { exact: true })).toBeVisible();
  }
  await page.setViewportSize({ width: 1280, height: 720 });
  await page.getByRole("link", { name: "Audit log" }).click();
  await expect(page.getByText("Security review")).toHaveCount(2);
  await expect(page.getByText("First Owner")).toBeVisible();
  await expect(page.getByText(/Revocation/)).toBeVisible();
  await check();
  await page.setViewportSize({ width: 390, height: 844 });
  await check();
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByLabel("Email address")).toBeVisible();
});
