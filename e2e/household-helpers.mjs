import { randomUUID } from "node:crypto";
import { expect } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";
import { legalVersion } from "../apps/web/src/lib/legal.ts";

export const origin =
  process.env.AMUNIVA_E2E_ORIGIN ?? "http://localhost:18502";
if (!/^http:\/\/localhost:\d+$/.test(origin)) throw new Error("Local E2E only");
const mailpit = process.env.AMUNIVA_E2E_MAILPIT ?? "http://127.0.0.1:18504";
if (!/^http:\/\/127\.0\.0\.1:\d+$/.test(mailpit))
  throw new Error("Local Mailpit only");
const headers = { Origin: origin, "Sec-Fetch-Site": "same-origin" };
export async function send(actor, path, data, status = 201) {
  const result = await actor.request.post(origin + "/api/v1/" + path, {
    headers: { ...headers, "Idempotency-Key": randomUUID() },
    data,
  });
  expect(result.status(), path).toBe(status);
  if (status === 201) return result.json();
}
export async function get(actor, path) {
  const response = await actor.request.get(origin + "/api/v1/" + path);
  expect(response.status(), path).toBe(200);
  return response.json();
}
export async function member(actor, password = randomUUID()) {
  const email = randomUUID() + "@example.test";
  const credentials = { email, password };
  await send(
    actor,
    "auth/register",
    { ...credentials, acceptedLegalVersion: legalVersion },
    202,
  );
  const token = await mailToken(
    email,
    /verify-email\?lang=es#token=([A-Za-z0-9_-]+)/,
  );
  await send(actor, "auth/email-verification/confirm", { token }, 204);
  await send(actor, "auth/login", credentials, 204);
  const space = (await get(actor, "spaces")).find((s) => s.kind === "PERSONAL");
  const { categories } = await get(
    actor,
    "spaces/" + space.id + "/categories?kind=EXPENSE",
  );
  return { email, space: space.id, categoryId: categories[0].id };
}
export async function waitForAnimations(actor) {
  await actor.evaluate(async () => {
    await document.fonts.ready;
    await Promise.allSettled(
      document
        .getAnimations()
        .filter(
          (a) =>
            a.playState === "running" &&
            Number.isFinite(a.effect?.getComputedTiming().endTime),
        )
        .map((a) => a.finished),
    );
  });
}

export async function audit(actor, stage, animated) {
  if (animated) {
    await expect
      .poll(() =>
        actor.evaluate(() =>
          document.getAnimations().some((a) => a.playState === "paused"),
        ),
      )
      .toBe(true);
  }
  // Retain explicit midpoint checks. All other transitions must have settled.
  await waitForAnimations(actor);
  const { violations } = await new AxeBuilder({ page: actor }).analyze();
  expect(
    violations
      .filter(
        (v) =>
          v.id === "color-contrast" ||
          ["serious", "critical"].includes(v.impact),
      )
      .map((v) => [v.id, v.nodes.map((n) => [n.target, n.failureSummary])]),
    stage,
  ).toEqual([]);
  if (animated)
    await actor.evaluate(() =>
      document
        .getAnimations()
        .filter((a) => a.playState === "paused")
        .forEach((a) => a.finish()),
    );
}

// Match the intended link even when Mailpit holds older messages for this user.
// Poll a boolean so a timeout never prints the token.
export async function mailToken(email, pattern) {
  let token;
  await expect
    .poll(async () => {
      const inbox = await (await fetch(mailpit + "/api/v1/messages")).json();
      for (const message of inbox.messages) {
        if (!message.To.some((recipient) => recipient.Address === email))
          continue;
        const mail = await (
          await fetch(mailpit + "/api/v1/message/" + message.ID)
        ).json();
        token = mail.Text.match(pattern)?.[1];
        if (token) return true;
      }
      return false;
    })
    .toBe(true);
  return token;
}

export async function pauseHouseholdAnimations(actor) {
  await actor.addInitScript(() => {
    document.addEventListener("animationstart", (event) => {
      // The dialog can start animating while the form still awaits its queries.
      // Freeze the container now and let the test wait for the actual fields.
      if (!event.target.matches(".shared-list > li, .ui-dialog[open]")) return;
      for (const animation of event.target.getAnimations()) {
        if (
          !["shared-enter", "ui-dialog-enter"].includes(animation.animationName)
        )
          continue;
        animation.pause();
        animation.currentTime = animation.effect.getTiming().duration / 2;
      }
    });
  });
}
