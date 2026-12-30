import { setTestFetch } from "./movement-form/test-request";
import { screen, waitFor } from "@testing-library/react";
import { createMemoryHistory } from "@tanstack/react-router";
import { it, expect } from "vitest";
import { renderRoute } from "../render-route.test-support";
import { makeRouter } from "../router";
import { takeLinkToken } from "../lib/link-token";

async function showPlus(indefinite = false, raw?: string) {
  const sent: unknown[] = [];
  setTestFetch(async (input: RequestInfo | URL) => {
    const request = input instanceof Request ? input : null;
    const path = String(request?.url ?? input).split("/api/v1/")[1];
    if (path === "me/profile")
      return Response.json({
        email: "actor@example.test",
        preferredLocale: "en",
        billingEnabled: true,
        hideAmountsByDefault: true,
        timeZone: "UTC",
      });
    if (path === "me/plus")
      return Response.json({
        plan: "PLUS",
        monthly: "6.99",
        annual: "59.99",
        indefinite,
        notice: "",
        history: [
          {
            term: "MONTH",
            amount: "6.99",
            state: "PAID",
            recorded: "2026-12-05T12:00:00Z",
          },
        ],
      });
    if (path === "me/plus/return") {
      sent.push(await request?.json());
      return Response.json({ status: "PENDING" });
    }
    if (path === "auth/session") return Response.json({ userId: "actor" });
    return Response.json([]);
  });
  const path = "/app/plus";
  await renderRoute(
    makeRouter(
      "en",
      createMemoryHistory({ initialEntries: [path] }),
      raw ? { path, token: raw } : undefined,
    ),
  );
  await screen.findByText("My purchases");
  return sent;
}

it("hides amounts visually and from assistive technologies", async () => {
  await showPlus();
  expect(screen.getAllByText("Amount hidden")).toHaveLength(3);
  expect(document.body.textContent).not.toMatch(/6\.99|59\.99/);
  expect(screen.getByRole("radio", { name: /12 months/ })).toBeVisible();
});
it("does not offer checkout during an indefinite gift", async () => {
  await showPlus(true);
  expect(screen.getByText(/no expiry date/)).toBeVisible();
  expect(
    screen.queryByRole("button", { name: "Continue to Wompi" }),
  ).toBeNull();
});
it("clears the return before routing, keeps signed decimal text and waits for confirmation", async () => {
  const raw =
    "?identificadorEnlaceComercio=ref&idTransaccion=tx&idEnlace=42&monto=6.990&hash=sig";
  history.replaceState(null, "", "/app/plus" + raw);
  const saved = takeLinkToken(location, history);
  expect(location.search).toBe("");
  const sent = await showPlus(false, saved);
  await waitFor(() =>
    expect(sent).toEqual([
      {
        order: "ref",
        transaction: "tx",
        link: "42",
        amount: "6.990",
        hash: "sig",
      },
    ]),
  );
  await screen.findByText(/still processing/);
  expect(screen.queryByText(/Payment confirmed/)).toBeNull();
  history.replaceState(null, "", "/");
});
