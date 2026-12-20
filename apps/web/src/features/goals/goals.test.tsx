import { setTestFetch } from "../movement-form/test-request";
import { watchDashboardInvalidation } from "../dashboard-invalidation.test-support";
import type { ApiSchemas } from "@amuniva/api-client";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { makeRouter } from "../../router";

const spaceId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a0";
const goalId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a1";
const goalPath = `/api/v1/spaces/${spaceId}/goals`;
const detailPath = `${goalPath}/${goalId}`;
const accountId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a3";
const contributionPath = detailPath + "/contributions";

const goal: ApiSchemas["Goal"] = {
  id: goalId,
  earmarks: [],
  name: "Trip",
  currency: "USD",
  target: "249.75",
  progress: "125.50",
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

function show({
  list = false,
  dashboard = false,
  path,
  rows = [goal],
  detail = goal,
  hidden = false,
  eligible = true,
  write,
}: {
  list?: boolean;
  dashboard?: boolean;
  path?: string;
  rows?: ApiSchemas["Goal"][];
  detail?: ApiSchemas["Goal"];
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
          accounts:
            !dashboard && eligible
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
        return Response.json({ categories: [] });
      case `/api/v1/spaces/${spaceId}/budgets`:
        return Response.json({ budgets: [] });
      case `/api/v1/spaces/${spaceId}/transactions`:
        return Response.json({ transactions: [], nextCursor: null });
      case `/api/v1/spaces/${spaceId}/obligations`:
        return Response.json({ obligations: [], nextCursor: null });
      case `/api/v1/spaces/${spaceId}/obligation-occurrences`:
        return Response.json({ occurrences: [], nextCursor: null });
      case goalPath:
        return Response.json({
          goals: url.searchParams.get("status") === "ARCHIVED" ? [] : rows,
        });
      case detailPath:
        return Response.json(detail);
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
      initialEntries: [
        path ??
          (dashboard ? "/app" : list ? "/app/goals" : `/app/goals/${goalId}`),
      ],
    }),
  );
  render(<RouterProvider router={router} />);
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
  show({ list: true });
  const bar = await screen.findByRole("progressbar", { name: "Goal progress" });
  expect(bar.getAttribute("aria-valuemin")).toBe("0");
  expect(bar.getAttribute("aria-valuemax")).toBe("100");
  expect(bar.getAttribute("aria-valuenow")).toBe("50.25");
  expect(bar.getAttribute("aria-valuetext")).toBe("50.25%");
  expect(screen.getByText("$125.50")).toBeTruthy();
  expect(screen.getByText("of $249.75")).toBeTruthy();
  expect(screen.getByText("50.25%")).toBeTruthy();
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

it("records a withdrawal, shows domain errors and retries unchanged input with the same key", async () => {
  const writes: { path: string; key: string | null; body: unknown }[] = [];
  const { router } = show({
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
  expect(writes[1]?.key).toBe(writes[0]?.key);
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

const later = {
  ...goal,
  id: "later",
  name: "Later goal",
  createdAt: "2026-12-10T00:00:00Z",
  targetDate: "2027-07-01",
};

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
    percentage: "50.25",
  },
  {
    rows: [later, { ...goal, targetDate: "2026-12-19" }],
    expected: goal,
    percentage: "50.25",
  },
  {
    rows: [
      { ...later, targetDate: "2026-12-17" },
      { ...goal, targetDate: "2026-12-18" },
    ],
    expected: goal,
    percentage: "50.25",
  },
  {
    rows: [
      { ...goal, targetDate: null },
      { ...later, targetDate: null },
    ],
    expected: later,
    percentage: "50.25",
  },
])(
  "shows the expected goal in the personal dashboard",
  async ({ rows, expected, percentage }) => {
    vi.setSystemTime(new Date("2026-12-19T18:00:00Z"));
    const { reads } = show({ dashboard: true, rows });
    const selected = await screen.findByRole("link", { name: expected.name });
    expect(selected.getAttribute("href")).toBe(`/app/goals/${expected.id}`);
    expect(screen.getByText("Goal progress")).toBeTruthy();
    expect(
      screen
        .getByRole("progressbar", { name: "Goal progress" })
        .getAttribute("value"),
    ).toBe(percentage);
    if (percentage === "100") expect(screen.getByText("Achieved")).toBeTruthy();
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
  show({ dashboard: true, rows: [] });
  fireEvent.click(await screen.findByRole("link", { name: "Create a goal" }));
  expect(
    await screen.findByRole("dialog", { name: "Create goal" }),
  ).toBeTruthy();
});

it.each(["true", "%22true%22"])(
  "opens the create dialog from a shared URL with create=%s",
  async (value) => {
    show({ path: `/app/goals?create=${value}` });
    expect(
      await screen.findByRole("dialog", { name: "Create goal" }),
    ).toBeTruthy();
  },
);

it("hides goal amounts and percentage in dashboard privacy mode", async () => {
  show({ dashboard: true, hidden: true });
  expect(await screen.findByRole("link", { name: "Trip" })).toBeTruthy();
  expect(document.body.textContent).not.toMatch(/125\.50|249\.75|50\.25/);
  expect(screen.queryByRole("progressbar")).toBeNull();
});

it("pins and unpins a goal with an accessible toggle and refreshes dashboard data", async () => {
  const rows = [{ ...goal }];
  const { router } = show({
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
  const { router } = show({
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
  show({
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
  show({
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
  show({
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
  show({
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
  show({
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
  show({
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
  show({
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
  show({ dashboard: true, rows: [{ ...goal, featured: true }] });
  const link = await screen.findByRole("link", { name: "Trip" });
  const card = link.closest(".goal-card");
  expect(
    card?.querySelector(".goal-feature-indicator svg.ui-icon path"),
  ).not.toBeNull();
  expect(
    screen.getByRole("progressbar", { name: "Goal progress" }),
  ).toHaveAttribute("aria-valuenow", "50.25");
});

it("links to account creation when no eligible account exists", async () => {
  show({ eligible: false });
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
  show({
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
    show({ list });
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
  show();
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
