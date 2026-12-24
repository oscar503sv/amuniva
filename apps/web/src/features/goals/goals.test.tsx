import { setTestFetch } from "../movement-form/test-request";
import { watchDashboardInvalidation } from "../dashboard-invalidation.test-support";
import type { ApiSchemas } from "@amuniva/api-client";
import { createMemoryHistory } from "@tanstack/react-router";
import { renderRoute } from "../../render-route.test-support";
import {
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { webcrypto } from "node:crypto";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { makeRouter } from "../../router";

const spaceId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a0";
const goalId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a1";
const goalPath = `/api/v1/spaces/${spaceId}/goals`;
const detailPath = `${goalPath}/${goalId}`;
const accountId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a3";
const contributionPath = detailPath + "/contributions";
const usePath = detailPath + "/uses";
const categoryId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a4";
const movementId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a5";
const activityPath = `/api/v1/spaces/${spaceId}/transactions`;

const goal: ApiSchemas["Goal"] = {
  id: goalId,
  earmarks: [],
  name: "Trip",
  currency: "USD",
  target: "249.75",
  progress: "125.50",
  used: "0.00",
  percentage: "50.25",
  achieved: false,
  featured: false,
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
  accountId: null,
  movementId: null,
  amount: "125.50",
  contributionDate: "2026-12-01",
  note: null,
  createdAt: "2026-12-01T00:00:00Z",
  voidedAt: null,
};

function failure(status: number, code: string, details: unknown = {}) {
  return Response.json(
    {
      error: {
        code,
        message: "PRIVATE RAW ERROR",
        requestId: "test",
        details,
      },
    },
    { status },
  );
}

async function show({
  list = false,
  dashboard = false,
  path,
  rows = [goal],
  detail = goal,
  history = [contribution],
  movement,
  hidden = false,
  eligible = true,
  write,
}: {
  list?: boolean;
  dashboard?: boolean;
  path?: string;
  rows?: ApiSchemas["Goal"][];
  detail?: ApiSchemas["Goal"] | (() => ApiSchemas["Goal"]);
  history?: ApiSchemas["GoalContribution"][];
  movement?: ApiSchemas["Movement"];
  hidden?: boolean;
  eligible?: boolean;
  write?: (request: Request) => Response | Promise<Response>;
} = {}) {
  const reads: string[] = [];
  setTestFetch(async (input, init) => {
    const request =
      typeof input === "string" ? new Request(input, init) : (input as Request);
    const url = new URL(request.url);
    if (request.method !== "GET") {
      if (!write) throw new Error(`Unexpected write ${url.pathname}`);
      return write(request);
    }
    reads.push(url.pathname);
    switch (url.pathname) {
      case "/api/v1/auth/session":
        return Response.json({ userId: "owner" });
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
          {
            id: "household",
            kind: "HOUSEHOLD",
            role: "ADMIN",
            currencyCode: "USD",
          },
          { id: spaceId, kind: "PERSONAL", role: "OWNER", currencyCode: "USD" },
        ]);
      case `/api/v1/spaces/${spaceId}/reminders`:
        return Response.json({ reminders: [], count: 0, nextCursor: null });
      case `/api/v1/spaces/${spaceId}/accounts`:
        return Response.json({
          accounts: eligible
            ? [
                {
                  id: accountId,
                  name: "Savings",
                  status: "ACTIVE",
                  type: "BANK",
                  class: "ASSET",
                  currency: "USD",
                  balance: "250.00",
                  available: "237.00",
                  earmarked: "13.00",
                },
                {
                  id: "other-account",
                  name: "Checking",
                  status: "ACTIVE",
                  type: "BANK",
                  class: "ASSET",
                  currency: "USD",
                  balance: "100.00",
                  available: "100.00",
                  earmarked: "0.00",
                },
              ]
            : [],
        });
      case `/api/v1/spaces/${spaceId}/categories`:
        return Response.json({
          categories: [
            { id: categoryId, name: "Travel", kind: "EXPENSE", active: true },
            {
              id: "archived-category",
              name: "Old travel",
              kind: "EXPENSE",
              active: false,
            },
          ],
        });
      case `/api/v1/spaces/${spaceId}/budgets`:
        return Response.json({ budgets: [] });
      case activityPath:
        return Response.json({
          transactions: movement ? [movement] : [],
          nextCursor: null,
        });
      case `${activityPath}/${movementId}`:
        return Response.json(movement);
      case `/api/v1/spaces/${spaceId}/obligations`:
        return Response.json({ obligations: [], nextCursor: null });
      case `/api/v1/spaces/${spaceId}/obligation-occurrences`:
        return Response.json({ occurrences: [], nextCursor: null });
      case goalPath:
        return Response.json({
          goals: url.searchParams.get("status") === "ARCHIVED" ? [] : rows,
        });
      case detailPath:
        return Response.json(typeof detail === "function" ? detail() : detail);
      case contributionPath:
        return Response.json({
          contributions: history,
          nextCursor: null,
        });
    }
    throw new Error(`Unexpected read ${url.pathname}`);
  });
  const router = makeRouter(
    "en",
    createMemoryHistory({
      initialEntries: [
        path ??
          (dashboard ? "/app" : list ? "/app/goals" : `/app/goals/${goalId}`),
      ],
    }),
  );
  await renderRoute(router);
  return { router, reads };
}

afterEach(() => {
  vi.useRealTimers();
});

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
  const { reads } = await show({ list: true });
  await waitFor(() => expect(reads).toContain(goalPath));
  const bar = await screen.findByRole("progressbar", { name: "Goal progress" });
  expect(bar.getAttribute("aria-valuemin")).toBe("0");
  expect(bar.getAttribute("aria-valuemax")).toBe("100");
  expect(bar.getAttribute("aria-valuenow")).toBe("50");
  expect(bar.getAttribute("aria-valuetext")).toBe("50%");
  expect(screen.getByText("$125.50")).toBeTruthy();
  expect(screen.getByText("of $249.75")).toBeTruthy();
  expect(screen.getByText("50%")).toBeTruthy();
  expect(
    document.querySelector(".goal-hero circle[stroke-dasharray]"),
  ).toHaveAttribute("stroke-dasharray", "50 100");
  expect(screen.getByRole("link", { name: "Trip" }).getAttribute("href")).toBe(
    `/app/goals/${goalId}`,
  );
  const star = screen.getByRole("button", { name: "Featured goal: Trip" });
  expect(star).toHaveAttribute("aria-pressed", "false");
  expect(star.querySelector("svg.ui-icon path")).not.toBeNull();
  expect(
    document.querySelector(".goal-card")?.querySelector("[style]"),
  ).toBeNull();
  fireEvent.change(screen.getByRole("combobox", { name: "Goal status" }), {
    target: { value: "ARCHIVED" },
  });
  expect(
    await screen.findByText("There are no goals with this status."),
  ).toBeTruthy();
});

it("records a withdrawal, shows domain errors and starts a new attempt after a definitive rejection", async () => {
  const writes: { path: string; key: string | null; body: unknown }[] = [];
  const { router } = await show({
    detail: {
      ...goal,
      earmarks: [
        {
          accountId,
          accountName: "Savings",
          amount: "125.50",
          overdrawn: false,
        },
      ],
    },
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
  expect(form.getByText("My space · Private")).toBeTruthy();
  expect(form.getAllByRole("button", { name: "Cancel" })).toHaveLength(1);
  expect(form.getByRole("button", { name: "Close" })).toBeTruthy();
  expect(
    await form.findByRole("option", { name: /Savings.*237.00/ }),
  ).toBeTruthy();
  fireEvent.change(form.getByRole("combobox", { name: "Account" }), {
    target: { value: accountId },
  });
  fireEvent.change(form.getByRole("combobox", { name: "Record type" }), {
    target: { value: "WITHDRAWAL" },
  });
  expect(form.getByRole("combobox", { name: "Account" })).toHaveValue(
    accountId,
  );
  expect(form.getAllByRole("option", { name: /Savings/ })).toHaveLength(1);
  expect(form.getByRole("option", { name: /Savings.*125.50/ })).toBeTruthy();
  expect(form.queryByRole("option", { name: /Checking/ })).toBeNull();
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
  expect(await form.findByText("Progress would fall below zero.")).toBeTruthy();
  expect(writes[0]).toMatchObject({
    path: contributionPath,
    key: expect.any(String),
    body: {
      accountId,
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
  expect(writes[1]?.key).not.toBe(writes[0]?.key);
  expect(screen.queryByText("PRIVATE RAW ERROR")).toBeNull();
  const expectInvalidation = watchDashboardInvalidation(
    router.options.context.queryClient,
    spaceId,
  );
  fireEvent.change(form.getByLabelText("Amount (USD)"), {
    target: { value: "5.50" },
  });
  fireEvent.click(save);
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes[2]?.key).not.toBe(writes[0]?.key);
  await expectInvalidation();
});

it("offers a single create action when there are no active goals", async () => {
  await show({ list: true, rows: [] });
  await screen.findByText("There are no goals with this status.");
  fireEvent.click(screen.getByRole("button", { name: "Create goal" }));
  expect(
    await screen.findByRole("dialog", { name: "Create goal" }),
  ).toBeVisible();
});

it("hides goal and history amounts and keeps the target out of the edit form in privacy mode", async () => {
  await show({ hidden: true });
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

const later = {
  ...goal,
  id: "later",
  name: "Later goal",
  createdAt: "2026-12-10T00:00:00Z",
  targetDate: "2027-07-01",
};

it("floors the ring and card percentages and reserves 100% for achieved goals", async () => {
  await show({
    list: true,
    rows: [
      { ...goal, featured: true, percentage: "100.00" },
      { ...later, percentage: "38.57" },
      {
        ...later,
        id: "completed",
        name: "Completed",
        percentage: "100.00",
        achieved: true,
      },
      { ...later, id: "invalid", name: "Invalid", percentage: "NaN" },
    ],
  });
  const bars = await screen.findAllByRole("progressbar", {
    name: "Goal progress",
  });
  expect(bars.map((bar) => bar.getAttribute("aria-valuenow"))).toEqual([
    "99",
    "38",
    "100",
    "0",
  ]);
  expect(
    document.querySelector(".goal-hero circle[stroke-dasharray]"),
  ).toHaveAttribute("stroke-dasharray", "99 100");
  for (const value of ["99%", "38%", "100%", "0%"])
    expect(screen.getByText(value)).toBeVisible();
  expect(screen.getByText("100%").closest(".goal-card")).toHaveTextContent(
    "Achieved",
  );
});

it("leads with the pinned goal and retains its status without progress clues in private mode", async () => {
  await show({
    list: true,
    hidden: true,
    rows: [
      goal,
      { ...later, featured: true, achieved: true, percentage: "100.00" },
    ],
  });
  const lead = await screen.findByRole("link", { name: later.name });
  expect(document.querySelector(".goal-grid a")).toBe(lead);
  expect(lead.closest(".goal-hero")).toHaveTextContent("Achieved");
  expect(screen.queryByRole("progressbar")).toBeNull();
  expect(document.querySelector("[stroke-dasharray]")).toBeNull();
  expect(document.body.innerHTML).not.toMatch(
    /125\.50|249\.75|50\.25|50%|100%/,
  );
});

it.each([
  {
    rows: [
      goal,
      { ...later, featured: true, achieved: true, percentage: "100.00" },
    ],
    expected: later,
    percentage: "100",
  },
  {
    rows: [
      later,
      { ...goal, id: "past", name: "Past goal", targetDate: "2026-12-18" },
      goal,
      {
        ...goal,
        id: "achieved",
        name: "Achieved earlier",
        targetDate: "2027-01-01",
        achieved: true,
      },
    ],
    expected: goal,
    percentage: "50",
  },
  {
    rows: [later, { ...goal, targetDate: "2026-12-19" }],
    expected: goal,
    percentage: "50",
  },
  {
    rows: [
      { ...later, targetDate: "2026-12-17" },
      { ...goal, targetDate: "2026-12-18" },
    ],
    expected: goal,
    percentage: "50",
  },
  {
    rows: [
      { ...goal, targetDate: null },
      { ...later, targetDate: null },
    ],
    expected: later,
    percentage: "50",
  },
])(
  "shows the expected goal in the personal dashboard",
  async ({ rows, expected, percentage }) => {
    vi.setSystemTime(new Date("2026-12-19T18:00:00Z"));
    const { reads } = await show({ dashboard: true, rows });
    const selected = await screen.findByRole("link", { name: expected.name });
    expect(selected.getAttribute("href")).toBe(`/app/goals/${expected.id}`);
    expect(screen.getByText("Goal progress")).toBeTruthy();
    expect(
      screen
        .getByRole("progressbar", { name: "Goal progress" })
        .getAttribute("value"),
    ).toBe(percentage);
    expect(screen.getByText(`${percentage}%`)).toBeVisible();
    if (percentage === "100") expect(screen.getByText("Achieved")).toBeTruthy();
    await waitFor(() =>
      expect(reads).toContain(`/api/v1/spaces/${spaceId}/categories`),
    );
    expect(
      [
        ...new Set(reads.filter((path) => path.startsWith("/api/v1/spaces/"))),
      ].sort(),
    ).toEqual(
      [
        "accounts",
        "budgets",
        "categories",
        "goals",
        "obligation-occurrences",
        "obligations",
        "reminders",
        "transactions",
      ]
        .map((resource) => `/api/v1/spaces/${spaceId}/${resource}`)
        .sort(),
    );
  },
);

it("offers to create a goal when the dashboard has none", async () => {
  await show({ dashboard: true, rows: [] });
  fireEvent.click(await screen.findByRole("link", { name: "Create a goal" }));
  expect(
    await screen.findByRole("dialog", { name: "Create goal" }),
  ).toBeTruthy();
});

it.each(["true", "%22true%22"])(
  "opens the create dialog from a shared URL with create=%s",
  async (value) => {
    await show({ path: `/app/goals?create=${value}` });
    expect(
      await screen.findByRole("dialog", { name: "Create goal" }),
    ).toBeTruthy();
  },
);

it("hides goal amounts and percentage in dashboard privacy mode", async () => {
  await show({ dashboard: true, hidden: true });
  expect(await screen.findByRole("link", { name: "Trip" })).toBeTruthy();
  expect(document.body.textContent).not.toMatch(/125\.50|249\.75|50\.25/);
  expect(screen.queryByRole("progressbar")).toBeNull();
});

it("pins and unpins a goal with an accessible toggle and refreshes dashboard data", async () => {
  const rows = [{ ...goal }];
  const { router } = await show({
    list: true,
    rows,
    write: async (request) => {
      expect(request.method).toBe("PATCH");
      expect(new URL(request.url).pathname).toBe(detailPath);
      const body = (await request.json()) as { featured: boolean };
      rows[0] = { ...goal, featured: body.featured };
      return Response.json(rows[0]);
    },
  });
  const star = await screen.findByRole("button", {
    name: "Featured goal: Trip",
  });
  expect(star.querySelector("svg.ui-icon path")).not.toBeNull();
  const expectInvalidation = watchDashboardInvalidation(
    router.options.context.queryClient,
    spaceId,
  );
  for (const featured of [true, false]) {
    expect(star.getAttribute("aria-pressed")).toBe(String(!featured));
    await waitFor(() =>
      expect((star as HTMLButtonElement).disabled).toBe(false),
    );
    fireEvent.click(star);
    await waitFor(() =>
      expect(star.getAttribute("aria-pressed")).toBe(String(featured)),
    );
  }
  await expectInvalidation();
});

it("refreshes dashboard data after voiding a progress record", async () => {
  const { router } = await show({
    write: (request) => {
      expect(request.method).toBe("POST");
      expect(new URL(request.url).pathname).toBe(
        `${contributionPath}/${contribution.id}/void`,
      );
      return new Response(null, { status: 204 });
    },
  });
  fireEvent.click(await screen.findByRole("button", { name: "Void record" }));
  const expectInvalidation = watchDashboardInvalidation(
    router.options.context.queryClient,
    spaceId,
  );
  fireEvent.click(
    within(screen.getByRole("dialog")).getByRole("button", {
      name: "Void record",
    }),
  );
  await expectInvalidation();
});

it("rejects a past target date when creating a goal", async () => {
  vi.setSystemTime(new Date("2026-12-20T03:00:00Z"));
  const writes: unknown[] = [];
  await show({
    list: true,
    write: (request) => {
      writes.push(request);
      return Response.json(goal, { status: 201 });
    },
  });
  fireEvent.click(await screen.findByRole("button", { name: "Create goal" }));
  const form = within(screen.getByRole("dialog", { name: "Create goal" }));
  const date = form.getByLabelText("Target date") as HTMLInputElement;
  expect(date.getAttribute("min")).toBe("2026-12-19");
  fireEvent.change(form.getByLabelText("Goal name"), {
    target: { value: "Trip" },
  });
  fireEvent.change(form.getByLabelText("Target amount (USD)"), {
    target: { value: "100.00" },
  });
  fireEvent.change(date, { target: { value: "2026-12-18" } });
  fireEvent.click(form.getByRole("button", { name: "Save" }));
  expect(
    await form.findByText("The target date can't be in the past."),
  ).toBeTruthy();
  expect(writes).toHaveLength(0);
});

it("edits an expired goal without changing its target date", async () => {
  vi.setSystemTime(new Date("2026-12-20T03:00:00Z"));
  const expired = { ...goal, targetDate: "2026-12-18" };
  const writes: unknown[] = [];
  await show({
    detail: expired,
    write: async (request) => {
      writes.push({ method: request.method, body: await request.json() });
      return Response.json({ ...expired, name: "Renamed" });
    },
  });
  fireEvent.click(await screen.findByRole("button", { name: "Edit goal" }));
  const form = within(screen.getByRole("dialog", { name: "Edit goal" }));
  const date = form.getByLabelText("Target date") as HTMLInputElement;
  expect(date.value).toBe("2026-12-18");
  expect(date.getAttribute("min")).toBe("2026-12-19");
  fireEvent.change(form.getByLabelText("Goal name"), {
    target: { value: "Renamed" },
  });
  fireEvent.click(form.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes).toEqual([
    {
      method: "PATCH",
      body: {
        name: "Renamed",
        target: "249.75",
        targetDate: "2026-12-18",
        note: null,
      },
    },
  ]);
});

it("maps a server target date validation error to the past-date message", async () => {
  vi.setSystemTime(new Date("2026-12-20T03:00:00Z"));
  await show({
    write: () => failure(400, "VALIDATION_FAILED", { fields: ["targetDate"] }),
  });
  fireEvent.click(await screen.findByRole("button", { name: "Edit goal" }));
  const form = within(screen.getByRole("dialog", { name: "Edit goal" }));
  fireEvent.change(form.getByLabelText("Target date"), {
    target: { value: "2027-04-01" },
  });
  fireEvent.click(form.getByRole("button", { name: "Save" }));
  expect(
    await form.findByText("The target date can't be in the past."),
  ).toBeTruthy();
});

it("accepts the profile's current date when the browser local date differs", async () => {
  vi.setSystemTime(new Date("2026-12-20T03:00:00Z"));
  const writes: unknown[] = [];
  await show({
    list: true,
    write: async (request) => {
      writes.push(await request.json());
      return Response.json(goal, { status: 201 });
    },
  });
  fireEvent.click(await screen.findByRole("button", { name: "Create goal" }));
  const form = within(screen.getByRole("dialog", { name: "Create goal" }));
  const date = form.getByLabelText("Target date") as HTMLInputElement;
  expect(date.getAttribute("min")).toBe("2026-12-19");
  fireEvent.change(form.getByLabelText("Goal name"), {
    target: { value: "Trip" },
  });
  fireEvent.change(form.getByLabelText("Target amount (USD)"), {
    target: { value: "100.00" },
  });
  fireEvent.change(date, { target: { value: "2026-12-19" } });
  fireEvent.click(form.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes).toEqual([
    { name: "Trip", target: "100.00", targetDate: "2026-12-19" },
  ]);
});

it("rejects a future contribution date and bounds the field to the profile's today", async () => {
  vi.setSystemTime(new Date("2026-12-20T03:00:00Z"));
  const writes: unknown[] = [];
  await show({
    write: (request) => {
      writes.push(request);
      return Response.json(contribution, { status: 201 });
    },
  });
  fireEvent.click(
    await screen.findByRole("button", {
      name: "Record a contribution or withdrawal",
    }),
  );
  const form = within(
    screen.getByRole("dialog", {
      name: "Record a contribution or withdrawal",
    }),
  );
  await form.findByRole("option", { name: /Savings/ });
  const date = form.getByLabelText("Record date") as HTMLInputElement;
  expect(date.getAttribute("max")).toBe("2026-12-19");
  expect(date.value).toBe("2026-12-19");
  fireEvent.change(form.getByLabelText("Amount (USD)"), {
    target: { value: "10.00" },
  });
  fireEvent.change(date, { target: { value: "2026-12-20" } });
  fireEvent.click(form.getByRole("button", { name: "Save" }));
  expect(
    await form.findByText("The contribution date can't be in the future."),
  ).toBeTruthy();
  expect(writes).toHaveLength(0);
});

it("maps a server contribution date validation error to the future-date message", async () => {
  vi.setSystemTime(new Date("2026-12-20T03:00:00Z"));
  await show({
    write: () =>
      failure(400, "VALIDATION_FAILED", { fields: ["contributionDate"] }),
  });
  fireEvent.click(
    await screen.findByRole("button", {
      name: "Record a contribution or withdrawal",
    }),
  );
  const form = within(
    screen.getByRole("dialog", {
      name: "Record a contribution or withdrawal",
    }),
  );
  await form.findByRole("option", { name: /Savings/ });
  fireEvent.change(form.getByRole("combobox", { name: "Account" }), {
    target: { value: accountId },
  });
  fireEvent.change(form.getByLabelText("Amount (USD)"), {
    target: { value: "10.00" },
  });
  fireEvent.click(form.getByRole("button", { name: "Save" }));
  expect(
    await form.findByText("The contribution date can't be in the future."),
  ).toBeTruthy();
});

it("highlights overdue goals and shows the achieved chip without marking achieved goals overdue", async () => {
  vi.setSystemTime(new Date("2026-12-19T18:00:00Z"));
  await show({
    list: true,
    rows: [
      {
        ...goal,
        id: "overdue",
        name: "Overdue goal",
        targetDate: "2026-12-18",
      },
      {
        ...later,
        id: "done",
        name: "Done goal",
        targetDate: "2026-12-18",
        achieved: true,
        percentage: "100.00",
      },
    ],
  });
  expect(await screen.findByText("Overdue")).toBeTruthy();
  expect(screen.getAllByText("Overdue")).toHaveLength(1);
  expect(screen.getByText("Achieved")).toBeTruthy();
  expect(
    screen.getAllByRole("progressbar", { name: "Goal progress" }),
  ).toHaveLength(2);
});

it("uses the shared progress bar and feature star on the dashboard overview", async () => {
  await show({ dashboard: true, rows: [{ ...goal, featured: true }] });
  const link = await screen.findByRole("link", { name: "Trip" });
  const card = link.closest(".goal-card");
  expect(
    card?.querySelector(".goal-feature-indicator svg.ui-icon path"),
  ).not.toBeNull();
  expect(
    screen.getByRole("progressbar", { name: "Goal progress" }),
  ).toHaveAttribute("aria-valuenow", "50");
});

it("links to account creation when no eligible account exists", async () => {
  await show({ eligible: false });
  fireEvent.click(
    await screen.findByRole("button", {
      name: "Record a contribution or withdrawal",
    }),
  );
  const dialog = within(screen.getByRole("dialog"));
  expect(
    await dialog.findByText("You need an active asset account to contribute."),
  ).toBeTruthy();
  expect(
    dialog.getByRole("link", { name: "Create account" }).getAttribute("href"),
  ).toContain("create=true");
});

it("shows per-account earmarks, a deficit, and legacy history", async () => {
  await show({
    detail: {
      ...goal,
      earmarks: [
        {
          accountId,
          accountName: "Savings",
          amount: "125.50",
          overdrawn: true,
        },
      ],
    },
  });
  expect(await screen.findByRole("link", { name: "Savings" })).toBeTruthy();
  expect(screen.getByText("Your earmarks exceed your balance")).toBeTruthy();
  expect(await screen.findByText("No account (legacy)")).toBeTruthy();
});

it.each([
  ["Create goal", true],
  ["Edit goal", false],
  ["Record a contribution or withdrawal", false],
  ["Void record", false],
  ["Archive goal", false],
] as const)(
  "shows one footer cancellation action and the X for %s",
  async (title, list) => {
    await show({ list });
    fireEvent.click(await screen.findByRole("button", { name: title }));
    const dialog = within(screen.getByRole("dialog", { name: title }));
    expect(dialog.getAllByRole("button", { name: "Cancel" })).toHaveLength(1);
    const close = dialog.getByRole("button", { name: "Close" });
    expect(close).toHaveTextContent(/^$/);
    expect(close.closest(".ui-dialog__header")).toContainElement(
      dialog.getByRole("heading"),
    );
    fireEvent.click(dialog.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog")).toBeNull();
  },
);

it("offers no withdrawal when the goal has no earmarks", async () => {
  await show();
  fireEvent.click(
    await screen.findByRole("button", {
      name: "Record a contribution or withdrawal",
    }),
  );
  const dialog = within(screen.getByRole("dialog"));
  fireEvent.change(dialog.getByRole("combobox", { name: "Record type" }), {
    target: { value: "WITHDRAWAL" },
  });
  expect(
    dialog.getByText("This goal has no earmarks to withdraw."),
  ).toBeTruthy();
  expect(dialog.queryByRole("combobox", { name: "Account" })).toBeNull();
  expect(dialog.getByRole("button", { name: "Save" })).toBeDisabled();
});

const goalWithEarmark: ApiSchemas["Goal"] = {
  ...goal,
  earmarks: [
    { accountId, accountName: "Savings", amount: "13.00", overdrawn: false },
  ],
};

const goalExpense: ApiSchemas["Movement"] = {
  id: movementId,
  type: "EXPENSE",
  accountId,
  counterAccountId: null,
  amount: "15.50",
  currency: "USD",
  effectiveDate: "2026-11-30",
  categoryId,
  description: "Train ticket",
  reversalOf: null,
  reversedBy: null,
  obligationPayment: null,
  adjustment: null,
  loanPayment: null,
  receivableCollection: null,
  installmentPlan: null,
  createdAt: "2026-12-01T00:00:00Z",
};

async function fillGoalUse() {
  fireEvent.click(await screen.findByRole("button", { name: "Use money" }));
  const dialog = await screen.findByRole("dialog", { name: "Use money" });
  const form = within(dialog);
  await form.findByRole("option", { name: "Travel" });
  fireEvent.change(form.getByLabelText("Amount (USD)"), {
    target: { value: "15.50" },
  });
  fireEvent.change(form.getByLabelText("Category"), {
    target: { value: categoryId },
  });
  fireEvent.change(form.getByLabelText("Description (optional)"), {
    target: { value: "Train ticket" },
  });
  return form;
}

it("records a goal expense with its own earmark, refreshes finance and restores focus", async () => {
  let body: unknown;
  let header: string | null = null;
  let uses = 0;
  const updated = { ...goalWithEarmark, used: "13.00", earmarks: [] };
  const { reads, router } = await show({
    detail: () => (uses ? updated : goalWithEarmark),
    write: async (request) => {
      expect(new URL(request.url).pathname).toBe(usePath);
      body = await request.json();
      header = request.headers.get("Idempotency-Key");
      uses++;
      return Response.json(
        { goal: updated, movement: goalExpense },
        { status: 201 },
      );
    },
  });
  const expectInvalidation = watchDashboardInvalidation(
    router.options.context.queryClient,
    spaceId,
  );
  const form = await fillGoalUse();
  expect(form.getByRole("button", { name: "Close" })).toBeTruthy();
  expect(form.getAllByRole("button", { name: "Cancel" })).toHaveLength(1);
  expect(form.getByText("My space · Private")).toBeTruthy();
  expect(form.getByRole("option", { name: /Savings.*13\.00/ })).toBeTruthy();
  expect(form.queryByRole("option", { name: /Checking/ })).toBeNull();
  expect(form.queryByRole("option", { name: "Old travel" })).toBeNull();
  expect(
    form.getByText("$2.50 will come from your available balance."),
  ).toBeTruthy();
  expect(form.getByLabelText("Date")).toHaveProperty(
    "value",
    form.getByLabelText("Date").getAttribute("max"),
  );
  const date = (form.getByLabelText("Date") as HTMLInputElement).value;
  const submit = form.getByRole("button", { name: "Use money" });
  fireEvent.click(submit);
  expect(submit).toHaveAttribute("aria-busy", "true");
  expect(form.getByRole("button", { name: "Close" })).toBeDisabled();
  fireEvent.click(submit);
  const status = await screen.findByText("Expense recorded using goal money.");
  expect(uses).toBe(1);
  expect(document.activeElement).toBe(status);
  expect(header).toBeTruthy();
  expect(body).toEqual({
    accountId,
    categoryId,
    amount: "15.50",
    effectiveDate: date,
    description: "Train ticket",
  });
  expect(reads.filter((path) => path === detailPath).length).toBeGreaterThan(1);
  expect(screen.queryByRole("button", { name: "Use money" })).toBeNull();
  await expectInvalidation();
});

it("keeps the same use key across a reload after a transient response", async () => {
  vi.stubGlobal("crypto", webcrypto);
  try {
    const keys: string[] = [];
    const write = (request: Request) => {
      keys.push(request.headers.get("Idempotency-Key") ?? "");
      return keys.length === 1
        ? failure(502, "INTERNAL_ERROR")
        : Response.json(
            { goal: goalWithEarmark, movement: goalExpense },
            { status: 201 },
          );
    };
    await show({ detail: goalWithEarmark, write });
    let form = await fillGoalUse();
    fireEvent.click(form.getByRole("button", { name: "Use money" }));
    await form.findByText(
      "The service is having a temporary problem. Try again in a moment.",
    );
    await waitFor(() => expect(keys).toHaveLength(1));
    cleanup();
    await show({ detail: goalWithEarmark, write });
    form = await fillGoalUse();
    fireEvent.click(form.getByRole("button", { name: "Use money" }));
    await screen.findByText("Expense recorded using goal money.");
    expect(keys).toEqual([keys[0], keys[0]]);
    expect(keys[0]).toBeTruthy();
  } finally {
    vi.unstubAllGlobals();
  }
});

it("shows a stale earmark error on its account control", async () => {
  await show({
    detail: goalWithEarmark,
    write: () => failure(422, "NO_EARMARK"),
  });
  const form = await fillGoalUse();
  fireEvent.click(form.getByRole("button", { name: "Use money" }));
  await form.findByText(
    "This account no longer has money set aside for this goal.",
  );
  expect(form.getByLabelText("Account")).toHaveAttribute(
    "aria-invalid",
    "true",
  );
  expect(form.getByLabelText("Amount (USD)")).toHaveAttribute(
    "aria-invalid",
    "false",
  );
});

it("shows used money separately and links to the expense detail", async () => {
  await show({
    detail: { ...goal, used: "13.00" },
    history: [
      { ...contribution, accountId, kind: "USE", amount: "13.00", movementId },
    ],
    movement: goalExpense,
  });
  expect(await screen.findByText("Used ·", { exact: false })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Use money" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Void record" })).toBeNull();
  const link = await screen.findByRole("link", { name: "View transaction" });
  expect(link.getAttribute("href")).toContain(`movementId=${movementId}`);
  fireEvent.click(link);
  const detail = await screen.findByRole("dialog", {
    name: "Transaction details",
  });
  await within(detail).findByText("Train ticket");
});

it("explains the restored earmark and identifies archived resources before confirming", async () => {
  await show({
    path: `/app/activity?movementId=${movementId.toUpperCase()}`,
    movement: {
      ...goalExpense,
      goalUse: {
        amount: "13.00",
        goalName: "Trip",
        accountName: "Savings",
        goalArchived: true,
        accountArchived: true,
      },
    },
  });
  const detail = within(
    await screen.findByRole("dialog", { name: "Transaction details" }),
  );
  fireEvent.click(
    await detail.findByRole("button", { name: "Reverse transaction" }),
  );
  expect(
    detail.getByText(
      "Reversing it will set aside $13.00 again for the goal “Trip”.",
    ),
  ).toHaveFocus();
  expect(
    detail.getByText(
      "Reactivate the account “Savings” to set aside the money again.",
    ),
  ).toBeVisible();
  expect(
    detail.getByText(
      "Reactivate the goal “Trip” to set aside the money again.",
    ),
  ).toBeVisible();
});
