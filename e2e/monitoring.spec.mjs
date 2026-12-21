import { test, expect } from "@playwright/test";

const origin = `http://localhost:${Number(process.env.PROXY_HOST_PORT ?? 18502)}`;
test.use({
  baseURL: origin,
  launchOptions: { executablePath: process.env.CHROMIUM_PATH },
});

test("deferred SDK sends only the error allowlist under Caddy CSP", async ({
  page,
  context,
}) => {
  const violations = [];
  await page.exposeFunction("reportPolicyViolation", (directive) =>
    violations.push(directive),
  );
  await page.addInitScript(() =>
    document.addEventListener("securitypolicyviolation", (e) =>
      window.reportPolicyViolation(e.effectiveDirective),
    ),
  );
  await context.addCookies([
    { name: "synthetic", value: "PRIVATE", url: origin },
  ]);
  const endpoint = origin + "/monitoring/envelope";
  await page.route(endpoint, (route) => route.fulfill({ status: 202 }));
  const chunk = page.waitForResponse(/\/assets\/monitoring-[\w-]+\.js$/);
  const response = await page.goto("/login?q=PRIVATE#token=PRIVATE");
  const policy = response.headers()["content-security-policy"];
  expect(policy).toContain("connect-src 'self' https://collector.invalid;");
  expect(policy).not.toMatch(/unsafe-|\*/);
  await expect(page.locator('input[name="email"]')).toBeVisible();
  const received = page.waitForRequest(endpoint);
  // Join the application's dynamic import before dispatching the synthetic fault.
  await page.evaluate(
    async (url) => {
      await import(url);
      const message = "PRIVATE person@example.test 8123.45 #token=PRIVATE";
      console.info(message);
      window.dispatchEvent(
        new ErrorEvent("error", { error: new TypeError(message), message }),
      );
    },
    (await chunk).url(),
  );
  const request = await received;
  const headers = await request.allHeaders();
  expect(headers.cookie).toBeUndefined();
  expect(headers.referer).toBeUndefined();
  expect(headers["content-type"]).toBe("application/x-sentry-envelope");
  const body = request.postData();
  expect(body).not.toMatch(/PRIVATE|person@example|8123\.45|#token|Mozilla/);
  const lines = body.trim().split("\n");
  expect(lines).toHaveLength(3);
  expect(JSON.parse(lines[1]).type).toBe("event");
  const event = JSON.parse(lines[2]);
  expect(event).toMatchObject({
    transaction: "/login",
    tags: { component: "web", browser: "Chrome" },
    exception: { values: [{ type: "TypeError", value: "TypeError" }] },
  });
  for (const key of [
    "request",
    "user",
    "extra",
    "breadcrumbs",
    "contexts",
    "message",
  ])
    expect(event).not.toHaveProperty(key);
  expect(violations).toEqual([]);
});
