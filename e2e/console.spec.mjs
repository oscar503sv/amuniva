import { test, expect } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";
import { randomUUID } from "node:crypto";
import {
  send,
  mailToken,
  origin as appOrigin,
  audit,
} from "./household-helpers.mjs";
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
  browser,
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
    // Entrance animations lower the contrast axe measures until they finish.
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
    expect(
      violations
        .filter((v) => ["critical", "serious"].includes(v.impact))
        .map((v) => ({
          id: v.id,
          targets: v.nodes.map((n) => [n.target, n.failureSummary]),
        })),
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
  await expect(
    page.getByRole("heading", { name: "Operations dashboard" }),
  ).toBeVisible();
  await expect(page.getByText("Active users · 30 days")).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "Needs your attention" }),
  ).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "Beta progress" }),
  ).toBeVisible();
  await expect(
    page.getByRole("navigation").getByRole("link", { name: "Home" }),
  ).toHaveAttribute("aria-current", "page");
  await expect(page.locator(".trend tbody tr")).toHaveCount(8);
  await check();
  await test.step("record a completed refund while checkout is disabled", async () => {
    await page
      .locator(".attention")
      .getByRole("link", { name: "Payments" })
      .click();
    await expect(page.getByLabel("Status")).toHaveValue("REVIEW");
    await expect(page.locator(".payments li")).toHaveCount(1);
    await page.getByRole("link", { name: /View payment/ }).click();
    await expect(
      page.getByText(/already had an approved payment/),
    ).toBeVisible();
    await page
      .getByRole("navigation")
      .getByRole("link", { name: "Payments" })
      .click();
    await expect(page.locator(".payments li")).toHaveCount(3);
    await page
      .locator(".payments li")
      .filter({ hasText: "Paid" })
      .getByRole("link", { name: /· 1 month/ })
      .click();
    await page.reload();
    await page.getByRole("button", { name: "Record refund" }).click();
    await expect(page.getByText("New start of the next period")).toBeVisible();
    const confirm = page.getByRole("button", { name: "Confirm record" });
    await expect(confirm).toBeDisabled();
    await page.getByLabel(/already issued the full refund/).check();
    await check();
    await confirm.click();
    await expect(
      page.getByRole("heading", { name: "Refund recorded" }),
    ).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Record refund" }),
    ).toHaveCount(0);
    await page
      .getByRole("navigation")
      .getByRole("link", { name: "Home" })
      .click();
  });
  await test.step("private beta invitation through Mailpit", async () => {
    const email = randomUUID() + "@example.test";
    const guestContext = await browser.newContext({ locale: "es-SV" });
    const guest = await guestContext.newPage();
    await guest.goto(appOrigin + "/register");
    await expect(
      guest.getByRole("heading", { name: "Amuniva está en beta privada" }),
    ).toBeVisible();
    await expect(
      guest.getByRole("link", { name: process.env.EMAIL_SUPPORT }),
    ).toHaveAttribute("href", "mailto:" + process.env.EMAIL_SUPPORT);
    await audit(guest, "private registration");
    await page.getByRole("link", { name: "Invitations" }).click();
    await page.getByLabel("Email address").fill(email);
    await expect(page.locator('[name="locale"]')).toHaveValue("en");
    await page.getByRole("button", { name: "Send invitation" }).click();
    await expect(
      page.locator(".members").getByText("Pending", { exact: true }),
    ).toBeVisible();
    await check();
    const invitation = await mailToken(
      email,
      /Create my account → (https?:\/\/[^\s]+\/register\?lang=en#token=[A-Za-z0-9_-]{43})/,
    );
    expect(new URL(invitation).origin).toBe(appOrigin);
    await guest.goto(invitation);
    await expect(
      guest.getByRole("heading", { name: "Create account" }),
    ).toBeVisible();
    await expect(guest.locator("html")).toHaveAttribute("lang", "en");
    expect(await guest.evaluate(() => location.hash.length)).toBe(0);
    const notice = guest.getByText(/Invitations last 7 days/);
    const contact = guest.getByRole("link", {
      name: process.env.EMAIL_SUPPORT,
    });
    await expect(notice).toBeVisible();
    await expect(contact).toHaveAttribute(
      "href",
      "mailto:" + process.env.EMAIL_SUPPORT,
    );
    const password = randomUUID();
    await guest.locator('[name="email"]').fill(email);
    for (const field of ["password", "confirmPassword"])
      await guest.locator('[name="' + field + '"]').fill(password);
    await guest.getByRole("checkbox").check();
    await guest.getByRole("button", { name: "Create account" }).click();
    await expect(
      guest.getByRole("heading", { name: "Check your email" }),
    ).toBeVisible();
    await expect(notice).toBeVisible();
    await expect(contact).toBeVisible();
    const verification = await mailToken(
      email,
      /Verify email → (https?:\/\/[^\s]+\/verify-email\?lang=en#token=[A-Za-z0-9_-]{43})/,
    );
    expect(new URL(verification).origin).toBe(appOrigin);
    await guest.goto(verification);
    await guest.getByRole("button", { name: "Verify email" }).click();
    await expect(
      guest.getByText("Your email has been verified."),
    ).toBeVisible();
    const welcome = await mailToken(
      email,
      /Open Amuniva → (https?:\/\/[^\s]+\/app\?lang=en)/,
    );
    expect(welcome).toBe(appOrigin + "/app?lang=en");
    await guest.goto(appOrigin + "/login");
    await guest.reload();
    await guest.getByRole("link", { name: "Forgot my password" }).click();
    await expect(
      guest.getByRole("heading", { name: "Recover password" }),
    ).toBeVisible();
    await guest.goBack();
    await guest.locator('[name="email"]').fill(email);
    await guest.locator('[name="password"]').fill(password);
    await guest.getByRole("button", { name: "Sign in" }).click();
    await expect(
      guest.getByRole("heading", { name: "My personal space" }),
    ).toBeVisible();
    await guest.goto(appOrigin + "/app?lang=es");
    await expect(
      guest.getByRole("heading", { name: "My personal space" }),
    ).toBeVisible();
    await expect(guest.locator("html")).toHaveAttribute("lang", "en");
    await guestContext.close();
    let searches = 0;
    page.on("request", (request) => {
      if (request.url().endsWith("/users/search")) searches++;
    });
    await page.reload();
    await expect(
      page.locator(".members").getByText("Accepted", { exact: true }),
    ).toBeVisible();
    await page.getByLabel("Status").selectOption("ACCEPTED");
    await page.getByRole("button", { name: "Filter" }).click();
    await expect(page).toHaveURL(/status=ACCEPTED/);
    await page.reload();
    const view = page.getByRole("button", { name: "View account" });
    await expect(view).toBeVisible();
    await page.keyboard.press("Tab");
    await expect(
      page.getByRole("link", { name: "Skip to content" }),
    ).toBeFocused();
    expect(searches).toBe(0);
    await view.click();
    await expect(page.getByRole("heading", { name: email })).toBeVisible();
    expect(searches).toBe(1);
    await expect(page.getByRole("heading", { name: email })).toBeFocused();
    expect(page.url()).toBe(origin + "/invitations?status=ACCEPTED");
    await page.reload();
    await expect(view).toBeVisible();
    expect(searches).toBe(1);
    await view.click();
    await expect(page.getByRole("heading", { name: email })).toBeFocused();
    await page.getByRole("button", { name: "Back to invitations" }).click();
    await expect(view).toBeFocused();
    expect(searches).toBe(2);
    await page.getByLabel("Status").selectOption("PENDING");
    await page.getByRole("button", { name: "Filter" }).click();
    const another = randomUUID() + "@example.test";
    await page.getByLabel("Email address").fill(another);
    await page.getByRole("button", { name: "Send invitation" }).click();
    const cancel = page.getByRole("button", {
      name: "Cancel invitation " + another,
    });
    await cancel.click();
    await expect(page.getByRole("dialog")).toBeVisible();
    await check();
    await page.keyboard.press("Escape");
    await expect(cancel).toBeFocused();
    await cancel.click();
    await page.getByRole("button", { name: "Confirm cancellation" }).click();
    await expect(page.getByText("Invitation cancelled.")).toBeVisible();
    await expect(cancel).toHaveCount(0);
    await expect(
      page.getByRole("heading", { name: "Last 30 days" }),
    ).toBeFocused();
  });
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
  async function checkManualPlus() {
    await expect(page.getByText("Plan · Free")).toBeVisible();
    for (const [action, plan] of [
      ["Grant Plus", "Plus"],
      ["Revoke Plus", "Free"],
    ]) {
      await page.getByRole("button", { name: action }).click();
      await page.getByLabel("Reason").fill("Beta invitation");
      await check();
      await page.getByRole("button", { name: "Confirm action" }).click();
      await expect(page.getByText("Plan · " + plan)).toBeVisible();
    }
  }
  await checkManualPlus();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("button", { name: home.name }).click();
  await expect(page.getByText(home.id)).toBeVisible();
  await checkManualPlus();
  await check();
  await page.getByRole("button", { name: /Back to user details/ }).click();
  await expect(page.getByRole("button", { name: home.name })).toBeFocused();
  await page.getByRole("button", { name: home.name }).click();
  await page.getByRole("button", { name: /View account/ }).click();
  await expect(page.getByRole("heading", { name: target })).toBeVisible();
  expect(page.url()).toBe(origin + "/users");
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
  const userId = await page.locator(".record-id span").textContent();
  await page.setViewportSize({ width: 360, height: 800 });
  const menu = page.getByRole("button", { name: "Menu" });
  await menu.click();
  await expect(menu).toHaveAttribute("aria-expanded", "true");
  await page.keyboard.press("Tab");
  await page.keyboard.press("Escape");
  await expect(menu).toBeFocused();
  await menu.click();
  await page.getByRole("link", { name: "Support" }).click();
  await page.getByRole("button", { name: "New ticket" }).waitFor();
  await page.reload();
  await page.getByRole("button", { name: "New ticket" }).click();
  await page.getByLabel("Subject").fill("Access review");
  await page.getByLabel("User UUID", { exact: true }).fill(userId);
  await page.getByLabel("Household UUID", { exact: true }).fill(home.id);
  await check();
  await page.getByRole("button", { name: "Create ticket" }).click();
  await expect(page).toHaveURL(/\/support\/[a-f0-9-]{36}$/);
  await page.reload();
  await expect(page.getByLabel("Assignee")).toContainText(
    "admin-console@example.test · Owner",
  );
  await page.getByRole("button", { name: "Assign to me" }).click();
  await expect(page.getByText("Ticket assignment")).toBeVisible();
  await page.getByLabel("Internal note").fill("Reviewed");
  await page.getByRole("button", { name: "Add note" }).click();
  await expect(page.getByText("Reviewed", { exact: true })).toBeVisible();
  await check();
  await page.getByRole("button", { name: /User UUID/ }).click();
  await expect(page.getByRole("heading", { name: target })).toBeVisible();
  await expect(page.getByRole("heading", { name: target })).toBeFocused();
  await page.getByRole("button", { name: /Back to ticket/ }).click();
  await expect(page.getByRole("button", { name: /User UUID/ })).toBeFocused();
  await page.getByRole("button", { name: /Household UUID/ }).click();
  await expect(page.getByRole("heading", { name: home.name })).toBeVisible();
  await expect(page.getByRole("heading", { name: home.name })).toBeFocused();
  await page.getByRole("button", { name: /Back to ticket/ }).click();
  await expect(
    page.getByRole("button", { name: /Household UUID/ }),
  ).toBeFocused();
  await page.getByLabel("Status").selectOption("RESOLVED");
  await page.getByRole("button", { name: "Change status" }).click();
  await expect(page.getByText("Status change")).toBeVisible();
  await page.getByLabel("Status").selectOption("CLOSED");
  await page.getByRole("button", { name: "Change status" }).click();
  await expect(page.getByText("Status change")).toHaveCount(2);
  await expect(page.getByRole("button", { name: "Add note" })).toHaveCount(0);
  await page.getByRole("button", { name: "Back to tickets" }).click();
  await page.getByLabel("Status").selectOption("CLOSED");
  await page.getByLabel("Assignee").selectOption({ label: "My tickets" });
  await page.getByRole("button", { name: "Filter" }).click();
  await expect(page.getByRole("link", { name: "Access review" })).toBeVisible();
  await check();
  await expect(page).toHaveURL(/status=CLOSED.*assignee=mine/);
  await page.getByRole("link", { name: "Access review" }).click();
  await expect(
    page.getByRole("heading", { name: "Access review" }),
  ).toBeVisible();
  await page.goBack();
  await expect(page.getByLabel("Status")).toHaveValue("CLOSED");
  await page.reload();
  await expect(page.getByLabel("Assignee")).toHaveValue("mine");
  await expect(page.getByRole("link", { name: "Access review" })).toBeVisible();
  await page.setViewportSize({ width: 1280, height: 720 });
  await page.getByRole("link", { name: "Audit log" }).click();
  await expect(page.getByText("Security review")).toHaveCount(2);
  await expect(page.getByText("Ticket created")).toBeVisible();
  await expect(page.getByText("Reviewed", { exact: true })).toHaveCount(0);
  await expect(page.getByText("First Owner")).toBeVisible();
  await expect(page.getByText(/Revocation/)).toBeVisible();
  await check();
  await page.setViewportSize({ width: 390, height: 844 });
  await check();
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByLabel("Email address")).toBeVisible();
});
