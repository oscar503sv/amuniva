import { setTestFetch } from "./movement-form/test-request";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { createMemoryHistory } from "@tanstack/react-router";
import { it, expect } from "vitest";
import { renderRoute } from "../render-route.test-support";
import { makeRouter } from "../router";
import { plusLabels } from "../lib/catalogs/plus";
import { takeLinkToken } from "../lib/link-token";

const paid = {
  gift: null,
  paid: "2028-07-02T01:00:00Z",
  grace: "2028-07-05T01:00:00Z",
};
const free = { plan: "FREE", gift: null, history: [] };

async function showPlus({
  raw,
  enabled = true,
  summary = {},
  result = "PENDING",
  hidden = true,
  locale = "en",
}: {
  raw?: string;
  enabled?: boolean;
  summary?: Record<string, unknown>;
  result?: "PENDING" | "CONFIRMED" | "INCOMPLETE" | "ERROR";
  hidden?: boolean;
  locale?: "en" | "es";
} = {}) {
  const sent: unknown[] = [];
  setTestFetch(async (input: RequestInfo | URL) => {
    const request = input instanceof Request ? input : null;
    const path = String(request?.url ?? input).split("/api/v1/")[1];
    if (path === "me/profile")
      return Response.json({
        email: "actor@example.test",
        preferredLocale: locale,
        billingEnabled: enabled,
        hideAmountsByDefault: hidden,
        timeZone: "America/El_Salvador",
      });
    if (path === "spaces")
      return Response.json([{ kind: "PERSONAL", role: "OWNER", id: "mine" }]);
    if (path === "spaces/mine/plan")
      return Response.json({
        name: "FREE",
        enforced: true,
        usage: [{ resource: "accounts", used: 3, limit: 5 }],
      });
    if (path === "me/plus")
      return Response.json({
        plan: "PLUS",
        monthly: "6.99",
        annual: "59.99",
        indefinite: false,
        gift: "2028-08-01T01:00:00Z",
        notice: "",
        paid: null,
        grace: null,
        history: [
          {
            term: "MONTH",
            amount: "6.99",
            state: "PAID",
            recorded: "2026-12-05T12:00:00Z",
            start: "2026-12-05T12:00:00Z",
            end: "2027-01-05T12:00:00Z",
          },
        ],
        ...summary,
      });
    if (path === "me/plus/return") {
      sent.push(await request?.json());
      return result === "ERROR"
        ? new Response(null, { status: 500 })
        : Response.json({ status: result });
    }
    if (path === "auth/session") return Response.json({ userId: "actor" });
    return Response.json([]);
  });
  const path = "/app/plus";
  await renderRoute(
    makeRouter(
      locale,
      createMemoryHistory({ initialEntries: [path] }),
      raw ? { path, token: raw } : undefined,
    ),
  );
  await screen.findByText(
    enabled ? plusLabels[locale].history : "Page not found",
  );
  return sent;
}

it("hides amounts visually and from assistive technologies", async () => {
  await showPlus();
  expect(screen.getAllByText("Amount hidden")).toHaveLength(5);
  expect(document.body.textContent).not.toMatch(/6\.99|59\.99|5\.00|23\.89/);
  expect(screen.getByRole("radio", { name: /12 months/ })).toBeVisible();
});
it("does not offer checkout during an indefinite gift", async () => {
  await showPlus({ summary: { indefinite: true, gift: null } });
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
  const sent = await showPlus({ raw: saved });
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
  await showPlus({ enabled: false });
  expect(screen.queryByText("My purchases")).toBeNull();
  expect(screen.queryByRole("link", { name: "Amuniva Plus" })).toBeNull();
});

it("does not accept duplicate signed parameters", async () => {
  const sent = await showPlus({ raw: "?idTransaccion=one&idTransaccion=two" });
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
  await showPlus({
    summary: { ...paid, gift: "2028-08-01T01:00:00Z", notice: "GRACE" },
  });
  expect(screen.getByText(/purchase extends your paid period/)).toBeVisible();
  expect(screen.queryByText(/your period starts today/)).toBeNull();
});

it.each(["es", "en"] as const)(
  "compares Free and Plus, including the refund but no mention of duplicate charges (%s)",
  async (locale) => {
    await showPlus({ summary: free, hidden: false, locale });
    const copy = plusLabels[locale];
    expect(await screen.findByRole("cell", { name: "5" })).toBeVisible();
    expect(screen.getByRole("cell", { name: "6" })).toBeVisible();
    expect(screen.getByText(copy.covers)).toBeVisible();
    expect(screen.getByText(copy.secure)).toBeVisible();
    expect(screen.getByText(copy.refund)).toHaveTextContent(/7/);
    expect(document.body.textContent).not.toMatch(
      /cobros dobles|duplicate charges/i,
    );
    expect(
      screen.getByRole("radio", { name: new RegExp(copy.MONTH) }),
    ).toBeChecked();
    expect(
      screen.getByRole("radio", { name: new RegExp(copy.YEAR) }),
    ).toHaveAccessibleName(/59\.99.*5\.00.*23\.89/);
  },
);

it.each([
  ["60.05", "5.00", "23.83"],
  ["60.06", "5.01", "23.82"],
  ["84.00", "7.00", null],
])(
  "rounds the equivalent for %s but uses the exact total for savings",
  async (annual, average, saving) => {
    await showPlus({ summary: { ...free, annual }, hidden: false });
    const year = screen.getByRole("radio", { name: /12 months/ });
    expect(year).toHaveAccessibleName(expect.stringContaining("$" + average));
    if (saving)
      expect(year).toHaveAccessibleName(
        expect.stringContaining("Save $" + saving),
      );
    else expect(year).not.toHaveAccessibleName(/Save/);
  },
);

it("keeps a current purchase closed and focuses the checked option when adding time", async () => {
  await showPlus({ summary: paid });
  expect(
    screen.getByText(/Your paid period ends on Jul 1, 2028/),
  ).toBeVisible();
  expect(document.body.textContent).not.toMatch(/grace|Jul 4, 2028/i);
  expect(screen.getByText(/Paid on Dec 5/)).toBeVisible();
  expect(screen.getByText(/Covers Dec 5.*Jan 5/)).toBeVisible();
  expect(screen.getByText(/Unlimited accounts/)).toBeVisible();
  const toggle = screen.getByRole("button", {
    name: "Add more time",
    expanded: false,
  });
  expect(screen.queryByRole("radio", { name: /months?/ })).toBeNull();
  fireEvent.click(toggle);
  expect(toggle).toHaveAttribute("aria-expanded", "true");
  expect(screen.getByRole("radio", { name: /1 month/ })).toHaveFocus();
  expect(screen.getByText(/Any time you add/)).toBeVisible();
  fireEvent.click(screen.getByRole("radio", { name: /12 months/ }));
  fireEvent.click(toggle);
  expect(screen.queryByRole("radio", { name: /months?/ })).toBeNull();
  fireEvent.click(toggle);
  expect(screen.getByRole("radio", { name: /12 months/ })).toHaveFocus();
});

it.each(["WEEK", "DAY", "GRACE"] as const)(
  "prioritizes renewal for %s",
  async (notice) => {
    await showPlus({ summary: { ...paid, notice } });
    expect(screen.getByText(plusLabels.en[notice])).toBeVisible();
    expect(screen.getByRole("group", { name: "Renew Plus" })).toBeVisible();
    expect(screen.queryByRole("button", { name: "Add more time" })).toBeNull();
    if (notice === "GRACE") {
      expect(
        screen.getByText(/You keep your benefits until Jul 4/),
      ).toBeVisible();
      expect(screen.getByText(/includes the grace days/)).toBeVisible();
    } else expect(document.body.textContent).not.toMatch(/grace/i);
  },
);

it("celebrates confirmation with the local expiry and a home link only", async () => {
  await showPlus({ raw: "?demo=1", result: "CONFIRMED", summary: paid });
  expect(await screen.findByText("Payment confirmed!")).toBeVisible();
  expect(screen.getByText("Plus is active").parentElement).toHaveTextContent(
    /Jul 1, 2028/,
  );
  expect(screen.getByRole("link", { name: "Home" })).toHaveAttribute(
    "href",
    "/app",
  );
  expect(screen.queryByRole("radio", { name: /months?/ })).toBeNull();
  expect(screen.queryByText("Add more time")).toBeNull();
});

it.each(["INCOMPLETE", "ERROR"] as const)(
  "never offers a new payment on %s",
  async (result) => {
    await showPlus({ raw: "?demo=1", result, summary: free });
    if (result === "ERROR")
      expect(
        await screen.findByRole("button", { name: "Try again" }),
      ).toBeVisible();
    else
      expect(
        await screen.findByText(/Payment was not confirmed/),
      ).toBeVisible();
    expect(screen.queryByRole("radio", { name: /months?/ })).toBeNull();
    expect(screen.queryByText("Continue to Wompi")).toBeNull();
  },
);

it("locks term changes and payment during Retry-After", async () => {
  await showPlus({ summary: free });
  setTestFetch(async (input) =>
    input instanceof Request && input.url.endsWith("/checkout")
      ? Response.json(
          { error: { code: "RATE_LIMITED" } },
          { status: 429, headers: { "Retry-After": "45" } },
        )
      : Response.json({ userId: "actor" }),
  );
  const pay = screen.getByRole("button", { name: "Continue to Wompi" });
  fireEvent.click(pay);
  await screen.findByRole("group", { name: /Too many attempts/ });
  expect(pay).toBeDisabled();
  expect(screen.getByRole("radio", { name: /12 months/ })).toBeDisabled();
});
