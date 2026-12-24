import { webcrypto } from "node:crypto";
import {
  SPACE_ID,
  ACC_BANK,
  CAT_FOOD,
  CAT_ARCHIVED,
  createdResponse,
  postCalls,
  renderAt,
  waitForForm,
  fillAmountAndSubmit,
} from "./movement-form.test-support";
import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { eventListKey } from "../../lib/queries/events";

afterEach(() => {
  vi.restoreAllMocks();
});
it.each([true, false])(
  "allows an expense when event lookup succeeds or fails (success=%s)",
  async (events) => {
    const { calls } = await renderAt(
      `/app/movements/new?accountId=${ACC_BANK}`,
      { events },
    );
    await waitForForm();
    if (events) {
      fireEvent.change(
        await screen.findByLabelText("Event or project (optional)"),
        { target: { value: CAT_FOOD } },
      );
    } else {
      await waitFor(() =>
        expect(calls.some((c) => c.path.includes("/event-budgets"))).toBe(true),
      );
      expect(screen.queryByLabelText("Event or project (optional)")).toBeNull();
    }
    await fillAmountAndSubmit("1.25");
    await waitFor(() => expect(postCalls(calls)).toHaveLength(1));
    expect(JSON.parse(postCalls(calls)[0]!.body).eventBudgetId).toBe(
      events ? CAT_FOOD : undefined,
    );
  },
);

it("keeps the selected event in a lost-response retry after it leaves the active list", async () => {
  vi.stubGlobal("crypto", webcrypto);
  let attempt = 0;
  const { calls, router } = await renderAt(
    `/app/movements/new?accountId=${ACC_BANK}`,
    {
      events: true,
      post: (body) =>
        ++attempt === 1
          ? Promise.reject(new TypeError("Failed to fetch"))
          : createdResponse(body),
    },
  );
  await waitForForm();
  fireEvent.change(
    await screen.findByLabelText("Event or project (optional)"),
    { target: { value: CAT_FOOD } },
  );
  await fillAmountAndSubmit("1.25");
  const retry = await screen.findByRole("button", { name: "Try again" });
  act(() => {
    router.options.context.queryClient.setQueryData(
      eventListKey(SPACE_ID, "ACTIVE"),
      { budgets: [] },
    );
  });
  await screen.findByText(/The selected event is no longer active/);
  fireEvent.click(retry);
  await screen.findByText("Movement saved.");
  const [first, second] = postCalls(calls);
  expect(JSON.parse(first!.body).eventBudgetId).toBe(CAT_FOOD);
  expect(second!.body).toBe(first!.body);
  expect(second!.headers.get("Idempotency-Key")).toBe(
    first!.headers.get("Idempotency-Key"),
  );
});

it.each([
  { status: 404, code: "NOT_FOUND", next: CAT_ARCHIVED },
  { status: 409, code: "EVENT_BUDGET_ARCHIVED", next: "" },
])(
  "requires an explicit replacement after event conflict $status without losing the draft",
  async ({ status, code, next }) => {
    vi.stubGlobal("crypto", webcrypto);
    let removed = false;
    const { calls } = await renderAt(
      `/app/movements/new?accountId=${ACC_BANK}`,
      {
        events: () =>
          Response.json({
            budgets: removed
              ? next
                ? [{ id: next, name: "Another trip" }]
                : []
              : [{ id: CAT_FOOD, name: "Trip" }],
          }),
        post: (body) => {
          if (removed) return createdResponse(body);
          removed = true;
          return Response.json(
            {
              error: {
                code,
                message: "Unavailable",
                requestId: "test",
                details: {},
              },
            },
            { status },
          );
        },
      },
    );
    await waitForForm();
    const select = await screen.findByLabelText("Event or project (optional)");
    fireEvent.change(select, { target: { value: CAT_FOOD } });
    await fillAmountAndSubmit("12.34");
    expect(await screen.findByText(/Choose another or select/)).toBeVisible();
    expect(
      screen.queryByText(/retry the same request|valid account or category/),
    ).toBeNull();
    const save = screen.getByRole("button", { name: "Save movement" });
    expect(save).toBeDisabled();
    expect(screen.getByLabelText("Amount")).toHaveValue("12.34");
    fireEvent.change(select, { target: { value: next } });
    fireEvent.click(save);
    await screen.findByText("Movement saved.");
    const [first, second] = postCalls(calls);
    expect(second!.headers.get("Idempotency-Key")).toBeTruthy();
    expect(second!.headers.get("Idempotency-Key")).not.toBe(
      first!.headers.get("Idempotency-Key"),
    );
    const original = JSON.parse(first!.body);
    delete original.eventBudgetId;
    expect(JSON.parse(second!.body)).toEqual(
      next ? { ...original, eventBudgetId: next } : original,
    );
  },
);

it("keeps a still-active event when a 404 concerns the account or category", async () => {
  const { calls } = await renderAt(`/app/movements/new?accountId=${ACC_BANK}`, {
    events: true,
    post: () =>
      Response.json(
        {
          error: {
            code: "NOT_FOUND",
            message: "Unavailable",
            requestId: "test",
            details: {},
          },
        },
        { status: 404 },
      ),
  });
  await waitForForm();
  const select = await screen.findByLabelText("Event or project (optional)");
  fireEvent.change(select, { target: { value: CAT_FOOD } });
  await fillAmountAndSubmit("2.00");
  expect(await screen.findByText(/valid account or category/)).toBeVisible();
  expect(calls.filter((c) => c.path.includes("/event-budgets"))).toHaveLength(
    2,
  );
  expect(screen.queryByText(/no longer active/)).toBeNull();
  expect(select).toHaveValue(CAT_FOOD);
});
