import { setTestFetch } from "../movement-form/test-request";
import type { ApiSchemas } from "@amuniva/api-client";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { beforeEach, expect, it } from "vitest";
import { makeRouter } from "../../router";

const spaceId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a0";
const goalId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a1";
const goalPath = `/api/v1/spaces/${spaceId}/goals`;
const detailPath = `${goalPath}/${goalId}`;
const contributionPath = detailPath + "/contributions";

const goal: ApiSchemas["Goal"] = {
  id: goalId,
  name: "Trip",
  currency: "USD",
  target: "249.75",
  progress: "125.50",
  percentage: "50.25",
  achieved: false,
  status: "ACTIVE",
  note: null,
  createdAt: "2026-12-01T00:00:00Z",
  updatedAt: "2026-12-01T00:00:00Z",
  archivedAt: null,
  targetDate: "2027-03-01",
};
const contribution: ApiSchemas["GoalContribution"] = {
  id: "0193d88a-9e4b-7ade-9856-a9c7ba23e6a2",
  kind: "CONTRIBUTION",
  amount: "125.50",
  contributionDate: "2026-12-01",
  note: null,
  createdAt: "2026-12-01T00:00:00Z",
  voidedAt: null,
};

function failure(status: number, code: string) {
  return Response.json(
    {
      error: {
        code,
        message: "PRIVATE RAW ERROR",
        requestId: "test",
        details: {},
      },
    },
    { status },
  );
}

function show({
  list = false,
  hidden = false,
  write,
}: {
  list?: boolean;
  hidden?: boolean;
  write?: (request: Request) => Response | Promise<Response>;
} = {}) {
  setTestFetch(async (input, init) => {
    const request =
      typeof input === "string" ? new Request(input, init) : (input as Request);
    const url = new URL(request.url);
    if (request.method !== "GET") {
      if (!write) throw new Error(`Unexpected write ${url.pathname}`);
      return write(request);
    }
    switch (url.pathname) {
      case "/api/v1/me/profile":
        return Response.json({
          email: "goal@example.test",
          displayName: null,
          preferredLocale: "en",
          timeZone: "America/El_Salvador",
          remindersEnabled: true,
          emailVerified: true,
          hideAmountsByDefault: hidden,
        });
      case "/api/v1/spaces":
        return Response.json([
          { id: spaceId, kind: "PERSONAL", role: "OWNER", currencyCode: "USD" },
        ]);
      case `/api/v1/spaces/${spaceId}/reminders`:
        return Response.json({ reminders: [], count: 0, nextCursor: null });
      case goalPath:
        return Response.json({
          goals: url.searchParams.get("status") === "ARCHIVED" ? [] : [goal],
        });
      case detailPath:
        return Response.json(goal);
      case contributionPath:
        return Response.json({
          contributions: [contribution],
          nextCursor: null,
        });
    }
    throw new Error(`Unexpected read ${url.pathname}`);
  });
  const router = makeRouter(
    "en",
    createMemoryHistory({
      initialEntries: [list ? "/app/goals" : `/app/goals/${goalId}`],
    }),
  );
  render(<RouterProvider router={router} />);
}

beforeEach(() => {
  sessionStorage.clear();
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = true;
      },
    },
    close: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = false;
      },
    },
  });
});

it("renders an accessible progress bar and filters archived goals", async () => {
  show({ list: true });
  const bar = await screen.findByRole("progressbar", { name: "Goal progress" });
  expect(bar.getAttribute("aria-valuemin")).toBe("0");
  expect(bar.getAttribute("aria-valuemax")).toBe("100");
  expect(bar.getAttribute("aria-valuenow")).toBe("50.25");
  expect(screen.getByText("$125.50 of $249.75")).toBeTruthy();
  expect(screen.getByRole("link", { name: "Trip" }).getAttribute("href")).toBe(
    `/app/goals/${goalId}`,
  );
  fireEvent.change(screen.getByRole("combobox", { name: "Goal status" }), {
    target: { value: "ARCHIVED" },
  });
  expect(
    await screen.findByText("There are no goals with this status."),
  ).toBeTruthy();
});

it("records a withdrawal, shows domain errors and retries unchanged input with the same key", async () => {
  const writes: { path: string; key: string | null; body: unknown }[] = [];
  show({
    write: async (request) => {
      writes.push({
        path: new URL(request.url).pathname,
        key: request.headers.get("Idempotency-Key"),
        body: await request.json(),
      });
      if (writes.length === 1) return failure(422, "GOAL_PROGRESS_NEGATIVE");
      if (writes.length === 2) return failure(409, "GOAL_STATE_CONFLICT");
      return Response.json(contribution, { status: 201 });
    },
  });
  fireEvent.click(
    await screen.findByRole("button", {
      name: "Record a contribution or withdrawal",
    }),
  );
  const dialog = screen.getByRole("dialog", {
    name: "Record a contribution or withdrawal",
  });
  const form = within(dialog);
  fireEvent.change(form.getByRole("combobox", { name: "Record type" }), {
    target: { value: "WITHDRAWAL" },
  });
  fireEvent.change(form.getByLabelText("Amount (USD)"), {
    target: { value: "130.25" },
  });
  fireEvent.change(form.getByLabelText("Record date"), {
    target: { value: "2026-12-05" },
  });
  fireEvent.change(form.getByLabelText("Note"), {
    target: { value: "Trip expense" },
  });
  const save = form.getByRole("button", { name: "Save" });
  fireEvent.click(save);
  expect(
    await form.findByText("Declared progress would fall below zero."),
  ).toBeTruthy();
  expect(writes[0]).toMatchObject({
    path: contributionPath,
    key: expect.any(String),
    body: {
      kind: "WITHDRAWAL",
      amount: "130.25",
      contributionDate: "2026-12-05",
      note: "Trip expense",
    },
  });
  fireEvent.click(save);
  expect(
    await form.findByText(
      "This goal is archived. Reactivate it to change its progress.",
    ),
  ).toBeTruthy();
  expect(writes[1]?.key).toBe(writes[0]?.key);
  expect(screen.queryByText("PRIVATE RAW ERROR")).toBeNull();
  fireEvent.change(form.getByLabelText("Amount (USD)"), {
    target: { value: "5.50" },
  });
  fireEvent.click(save);
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes[2]?.key).not.toBe(writes[0]?.key);
});

it("hides goal and history amounts and keeps the target out of the edit form in privacy mode", async () => {
  show({ hidden: true });
  expect(await screen.findByRole("heading", { name: "Trip" })).toBeTruthy();
  expect(await screen.findByText("Contribution")).toBeTruthy();
  expect(screen.getAllByText("Amount hidden")).toHaveLength(3);
  expect(document.body.textContent).not.toMatch(/125\.50|249\.75|50\.25/);
  expect(screen.queryByRole("progressbar")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Edit goal" }));
  const field = within(screen.getByRole("dialog")).getByLabelText(
    "Target amount (USD)",
  ) as HTMLInputElement;
  expect(field.type).toBe("password");
  expect(field.value).toBe("");
});
