import { setTestFetch } from "./movement-form/test-request";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { createMemoryHistory } from "@tanstack/react-router";
import { it, expect } from "vitest";
import { renderRoute } from "../render-route.test-support";
import { makeRouter } from "../router";
import { takeLinkToken } from "../lib/link-token";

async function showPlus(
  indefinite = false,
  raw?: string,
  enabled = true,
  grace = false,
) {
  const sent: unknown[] = [];
  setTestFetch(async (input: RequestInfo | URL) => {
    const request = input instanceof Request ? input : null;
    const path = String(request?.url ?? input).split("/api/v1/")[1];
    if (path === "me/profile")
      return Response.json({
        email: "actor@example.test",
        preferredLocale: "en",
        billingEnabled: enabled,
        hideAmountsByDefault: true,
        timeZone: "America/El_Salvador",
      });
    if (path === "me/plus")
      return Response.json({
        plan: "PLUS",
        monthly: "6.99",
        annual: "59.99",
        indefinite,
        gift: indefinite ? null : "2028-08-01T01:00:00Z",
        notice: grace ? "GRACE" : "",
        paid: grace ? "2028-07-02T01:00:00Z" : null,
        grace: grace ? "2028-07-05T01:00:00Z" : null,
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
  await screen.findByText(enabled ? "My purchases" : "Page not found");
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
  expect(
    screen.queryByRole("button", { name: "Continue to Wompi" }),
  ).toBeNull();
  expect(screen.queryByText(/Payment confirmed/)).toBeNull();
  history.replaceState(null, "", "/");
});

it("hides the plan route and links when disabled", async () => {
  await showPlus(false, undefined, false);
  expect(screen.queryByText("My purchases")).toBeNull();
  expect(screen.queryByRole("link", { name: "Amuniva Plus" })).toBeNull();
});

it("does not accept duplicate signed parameters", async () => {
  const sent = await showPlus(false, "?idTransaccion=one&idTransaccion=two");
  await waitFor(() => expect(sent[0]).toMatchObject({ transaction: "" }));
});

it("explains overlapping gifts before checkout in the profile time zone", async () => {
  await showPlus();
  expect(screen.getByText(/your period starts today/)).toHaveTextContent(
    /Jul 31, 2028/,
  );
  expect(document.body.textContent).not.toContain("UTC");
});

it("blocks a second purchase while preparing the hosted checkout", async () => {
  await showPlus();
  let resolve!: (response: Response) => void;
  const pending = new Promise<Response>((done) => {
    resolve = done;
  });
  let posts = 0;
  setTestFetch(async (input) => {
    if (input instanceof Request && input.url.endsWith("/me/plus/checkout")) {
      posts++;
      return pending;
    }
    return Response.json({ userId: "actor" });
  });
  const pay = screen.getByRole("button", { name: "Continue to Wompi" });
  fireEvent.click(pay);
  await screen.findByText(/Preparing your payment/);
  expect(pay).toBeDisabled();
  fireEvent.click(pay);
  await waitFor(() => expect(posts).toBe(1));
  resolve(Response.json({ code: "CHECKOUT_DAILY_LIMIT" }, { status: 409 }));
  await waitFor(() => expect(pay).toBeEnabled());
  expect(posts).toBe(1);
});

it("extends the expired paid period when grace overlaps a gift", async () => {
  await showPlus(false, undefined, true, true);
  expect(screen.getByText(/purchase extends your paid period/)).toBeVisible();
  expect(screen.queryByText(/your period starts today/)).toBeNull();
});
