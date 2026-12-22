import { setTestFetch } from "../movement-form/test-request";
import type { ApiSchemas } from "@amuniva/api-client";
import { createMemoryHistory } from "@tanstack/react-router";
import { renderRoute } from "../../render-route.test-support";
import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { beforeEach, expect, it } from "vitest";
import { spacePlanKey } from "../../lib/queries/plan";
import { makeRouter } from "../../router";

const spaceId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a0";
const personalId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a1";
const adminId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a2";
const memberId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a3";
const root = `/api/v1/spaces/${spaceId}`;
const household: ApiSchemas["Space"] = {
  id: spaceId,
  kind: "HOUSEHOLD",
  currencyCode: "USD",
  role: "ADMIN",
  name: "My home",
};
const initialMembers: ApiSchemas["HouseholdMember"][] = [
  {
    id: adminId,
    displayName: "Alex",
    role: "ADMIN",
    joinedAt: "2026-12-01T00:00:00Z",
    isSelf: true,
  },
  {
    id: memberId,
    displayName: "Sam",
    role: "MEMBER",
    joinedAt: "2026-12-02T00:00:00Z",
    isSelf: false,
  },
];

type Write = {
  method: string;
  path: string;
  key: string | null;
  body?: unknown;
};

async function show(
  start?: ApiSchemas["Space"],
  failFirstCreate = false,
  loadPlan?: () => Response | Promise<Response>,
  initialGoals: ApiSchemas["HouseholdGoal"][] = [],
  history?: (cursor: string | null) => Response,
) {
  let current = start;
  let members = initialMembers.map((member) => ({
    ...member,
    isSelf: member.id === (start?.role === "MEMBER" ? memberId : adminId),
  }));
  const writes: Write[] = [];
  let goals = initialGoals;
  setTestFetch(async (input, init) => {
    const request =
      typeof input === "string" ? new Request(input, init) : (input as Request);
    const { pathname } = new URL(request.url);
    if (request.method === "GET") {
      switch (pathname) {
        case "/api/v1/me/profile":
          return Response.json({
            email: "fixture@example.test",
            displayName: null,
            preferredLocale: "en",
            timeZone: "America/El_Salvador",
            remindersEnabled: true,
            emailVerified: true,
          });
        case "/api/v1/spaces":
          return Response.json([
            {
              id: personalId,
              kind: "PERSONAL",
              role: "OWNER",
              currencyCode: "USD",
              name: "Personal",
            },
            ...(current ? [current] : []),
          ]);
        case `/api/v1/spaces/${personalId}/reminders`:
          return Response.json({ reminders: [], count: 0, nextCursor: null });
        case "/api/v1/auth/session":
          return Response.json({ userId: adminId });
        case root + "/household-goals/" + memberId + "/contributions":
          if (history)
            return history(new URL(request.url).searchParams.get("cursor"));
          throw new Error("Unexpected history request");
        case "/api/v1/spaces/" + personalId + "/accounts":
          return Response.json({
            accounts: [{ id: personalId, name: "Wallet", type: "CASH" }],
          });
        case "/api/v1/spaces/" + personalId + "/categories":
          return Response.json({
            categories: [{ id: adminId, name: "Trip", active: true }],
          });
        case root + "/household-goals":
          return Response.json(goals);
        case "/api/v1/spaces/" + personalId + "/household-earmarks":
          return Response.json([]);
        case root + "/plan":
          if (loadPlan) return loadPlan();
          return Response.json({
            name: "FREE",
            version: 1,
            enforced: false,
            usage: [{ resource: "members", used: 2, limit: 6 }],
          });
        case root + "/members":
          return Response.json(members);
        case root + "/invitations":
          return Response.json([]);
        case "/api/v1/household-invitations":
          return Response.json([]);
        case "/api/v1/me/shared-expense-inbox":
          return Response.json({ items: [], nextCursor: null });
        case root + "/shared-expenses/default-split":
          return Response.json({ splitMethod: "EQUAL", weights: [] });
      }
    }
    const key = request.headers.get("Idempotency-Key");
    switch (request.method + " " + pathname) {
      case "POST " + root + "/household-goals/" + memberId + "/uses":
        return Response.json(
          {
            error: {
              code: "INSUFFICIENT_CASH",
              message: "PRIVATE",
              details: {},
              requestId: "test",
            },
          },
          { status: 422 },
        );
      case "POST " + root + "/household-goals": {
        const body = (await request.json()) as ApiSchemas["HouseholdGoalInput"];
        writes.push({ method: "POST", path: pathname, key, body });
        goals = [
          {
            id: memberId,
            name: body.name,
            target: body.target,
            targetDate: null,
            canEdit: true,
            status: "ACTIVE",
            reserved: "0.00",
            used: "0.00",
            committed: "0.00",
            progress: "0.00",
            spendable: "0.00",
            contributions: [],
          },
        ];
        return Response.json({ id: memberId }, { status: 201 });
      }
      case "POST /api/v1/households": {
        const body = (await request.json()) as { name: string };
        writes.push({ method: "POST", path: pathname, key, body });
        if (failFirstCreate && writes.length === 1) {
          return Response.json(
            {
              error: {
                code: "TRANSIENT_CONFLICT",
                requestId: "test",
                message: "PRIVATE RAW ERROR",
                details: {},
              },
            },
            { status: 503 },
          );
        }
        current = { ...household, name: body.name };
        return Response.json(current, { status: 201 });
      }
      case "PATCH " + root: {
        const body = (await request.json()) as { name: string };
        writes.push({ method: "PATCH", path: pathname, key, body });
        current = { ...household, name: body.name };
        return Response.json(current);
      }
      case "PATCH " + root + "/members/" + memberId: {
        const body = (await request.json()) as { role: "ADMIN" | "MEMBER" };
        writes.push({ method: "PATCH", path: pathname, key, body });
        members = members.map((member) =>
          member.id === memberId ? { ...member, role: body.role } : member,
        );
        return new Response(null, { status: 204 });
      }
      case "DELETE " + root + "/members/" + memberId:
        writes.push({ method: "DELETE", path: pathname, key });
        members = members.filter((member) => member.id !== memberId);
        return new Response(null, { status: 204 });
    }
    throw new Error(`Unexpected request ${request.method} ${pathname}`);
  });

  const router = makeRouter(
    "en",
    createMemoryHistory({ initialEntries: ["/app/household"] }),
  );
  await renderRoute(router);
  return { writes, client: router.options.context.queryClient };
}

beforeEach(() => {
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

it("creates from the empty state and retries the same normalized name with the original key", async () => {
  const { writes } = await show(undefined, true);
  expect(
    await screen.findByRole("link", { name: "Household" }),
  ).toHaveAttribute("href", "/app/household");
  fireEvent.click(
    await screen.findByRole("button", { name: "Create household" }),
  );
  const dialog = within(
    screen.getByRole("dialog", { name: "Create household" }),
  );
  fireEvent.click(dialog.getByRole("button", { name: "Create household" }));
  expect(dialog.getByRole("alert")).toHaveTextContent(
    "Enter a name of 1 to 80 characters.",
  );
  expect(writes).toHaveLength(0);
  fireEvent.change(dialog.getByRole("textbox", { name: "Household name" }), {
    target: { value: "  Casa nueva  " },
  });
  fireEvent.click(dialog.getByRole("button", { name: "Create household" }));
  fireEvent.click(await dialog.findByRole("button", { name: "Try again" }));
  expect(
    await screen.findByRole("heading", { name: "Casa nueva" }),
  ).toBeVisible();
  expect(await screen.findByText("Sam")).toBeVisible();
  expect(screen.queryByText("PRIVATE RAW ERROR")).toBeNull();
  expect(writes).toHaveLength(2);
  expect(writes[0]).toEqual({
    method: "POST",
    path: "/api/v1/households",
    key: expect.any(String),
    body: { name: "Casa nueva" },
  });
  expect(writes[1]).toEqual(writes[0]);
});

it("explains what leaving means before the only admin opens the dialog", async () => {
  const { writes } = await show(household);
  expect(
    await screen.findByRole("heading", { name: "Your membership" }),
  ).toBeVisible();
  expect(screen.queryByRole("button", { name: /Remove as admin/ })).toBeNull();
  const leave = screen.getByRole("button", { name: "Leave household" });
  expect(leave).toHaveAccessibleDescription(
    "When you leave, you’ll no longer see household expenses and balances. Your personal accounts won’t change.",
  );
  fireEvent.click(leave);
  const dialog = within(
    screen.getByRole("dialog", { name: "Leave household" }),
  );
  expect(
    dialog.getByText(
      "Assign another administrator before leaving the household.",
    ),
  ).toBeVisible();
  expect(
    dialog.getByRole("button", { name: "Leave household" }),
  ).toBeDisabled();
  expect(writes).toHaveLength(0);
});

it("lets admins rename, change a role and confirm removal", async () => {
  const { writes } = await show(household);
  fireEvent.click(
    await screen.findByRole("button", { name: "Rename household" }),
  );
  const rename = within(
    screen.getByRole("dialog", { name: "Rename household" }),
  );
  fireEvent.change(rename.getByRole("textbox", { name: "Household name" }), {
    target: { value: "New name" },
  });
  fireEvent.click(rename.getByRole("button", { name: "Save name" }));
  expect(
    await screen.findByRole("heading", { name: "New name" }),
  ).toBeVisible();

  fireEvent.click(
    await screen.findByRole("button", { name: "Make admin · Sam" }),
  );
  const role = within(screen.getByRole("dialog", { name: "Make admin" }));
  fireEvent.click(role.getByRole("button", { name: "Make admin" }));
  expect(
    await screen.findByRole("button", { name: "Remove as admin · Sam" }),
  ).toBeVisible();
  expect(screen.queryByRole("button", { name: "Remove · Alex" })).toBeNull();

  fireEvent.click(screen.getByRole("button", { name: "Remove · Sam" }));
  const remove = within(screen.getByRole("dialog", { name: "Remove member" }));
  expect(
    remove.getByText(
      "Remove Sam from the household? They will lose access to it.",
    ),
  ).toBeVisible();
  expect(writes).toHaveLength(2);
  fireEvent.click(remove.getByRole("button", { name: "Remove" }));
  await waitFor(() =>
    expect(screen.queryByRole("button", { name: "Remove · Sam" })).toBeNull(),
  );
  expect(writes).toEqual([
    { method: "PATCH", path: root, key: null, body: { name: "New name" } },
    {
      method: "PATCH",
      path: root + "/members/" + memberId,
      key: null,
      body: { role: "ADMIN" },
    },
    { method: "DELETE", path: root + "/members/" + memberId, key: null },
  ]);
});

it("shows the member list without administrative controls to members", async () => {
  const { writes } = await show({ ...household, role: "MEMBER" });
  expect(await screen.findByText("Sam")).toBeVisible();
  expect(await screen.findByText("2/6 spots used")).toBeVisible();
  expect(screen.queryByText(/Plan ·/)).toBeNull();
  expect(screen.queryByText(/2 \/ 2|Limit reached/)).toBeNull();
  expect(screen.getByText("Admin")).toBeVisible();
  expect(screen.getByText("Member")).toBeVisible();
  expect(
    screen.queryByRole("button", {
      name: /rename household|make admin|change to member|remove/i,
    }),
  ).toBeNull();
  expect(writes).toHaveLength(0);
});

it("links to both household areas and identifies the private transaction destination", async () => {
  await show({ ...household, role: "MEMBER" });
  expect(
    await screen.findByRole("link", { name: "View expenses" }),
  ).toHaveAttribute("href", "/app/household/expenses");
  expect(screen.getByRole("link", { name: "Check balances" })).toHaveAttribute(
    "href",
    "/app/household/balances",
  );
  expect(
    screen.getByRole("link", { name: "New transaction" }),
  ).toHaveAccessibleDescription("Only in My space");
});

it("keeps the roster and structural capacity when plan lookup fails", async () => {
  await show(household, false, () => new Response(null, { status: 500 }));
  expect(await screen.findByText("2/6 spots used")).toBeVisible();
  expect(screen.queryByText(/Plan ·|Try again|Limit reached/)).toBeNull();
});

it("hides unknown limits during the first lookup and after a failed refresh", async () => {
  let resolve!: (value: Response) => void;
  const pending = new Promise<Response>((done) => {
    resolve = done;
  });
  let reload = false;
  const home = { ...household, planLimitsEnforced: true };
  const { client } = await show(home, false, () =>
    reload ? new Response(null, { status: 500 }) : pending,
  );
  expect(await screen.findByText("Sam")).toBeVisible();
  expect(screen.queryByText(/spots used/)).toBeNull();
  resolve(
    Response.json({
      name: "FREE",
      version: 1,
      enforced: true,
      usage: [{ resource: "members", used: 2, limit: 2 }],
    }),
  );
  expect(await screen.findByText(/2 \/ 2/)).toBeVisible();
  reload = true;
  await act(() =>
    client.invalidateQueries({ queryKey: spacePlanKey(spaceId) }),
  );
  await waitFor(() => expect(screen.queryByText(/Plan ·/)).toBeNull());
  expect(screen.queryByText(/spots used|Try again/)).toBeNull();
  expect(screen.getByText("Sam")).toBeVisible();
});

it("labels member usage without exposing pending invitations", async () => {
  const home = {
    ...household,
    role: "MEMBER" as const,
    planLimitsEnforced: true,
  };
  await show(home, false, () =>
    Response.json({
      name: "FREE",
      version: 1,
      enforced: true,
      usage: [{ resource: "members", used: 2, limit: 2 }],
    }),
  );
  expect(await screen.findByText(/2 \/ 2/)).toBeVisible();
  expect(screen.getByText("Members", { selector: "dt" })).toBeVisible();
  expect(screen.queryByText("Members and pending invitations")).toBeNull();
});

it("creates shared savings lazily and masks the goal amount", async () => {
  const { writes } = await show(household);
  expect(
    await screen.findByRole("heading", { name: "Household goals", level: 3 }),
  ).toBeVisible();
  const link = await screen.findByRole("link", { name: "View all goals" });
  expect(link).toHaveAttribute("href", "/app/household/goals");
  fireEvent.click(link);
  expect(
    await screen.findByRole("heading", { name: "Household goals", level: 1 }),
  ).toBeVisible();
  expect(await screen.findByText(/No shared goals yet/)).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Create goal" }));
  const dialog = within(screen.getByRole("dialog"));
  fireEvent.change(dialog.getByLabelText("Goal name"), {
    target: { value: " Journey " },
  });
  fireEvent.change(dialog.getByLabelText("Target amount (USD)"), {
    target: { value: "1234.5" },
  });
  const submit = dialog.getByRole("button", { name: "Create goal" });
  fireEvent.click(submit);
  fireEvent.click(submit);
  expect(await screen.findByRole("heading", { name: "Journey" })).toBeVisible();
  expect(writes).toEqual([
    {
      method: "POST",
      path: root + "/household-goals",
      key: expect.any(String),
      body: {
        name: "Journey",
        target: "1234.50",
        status: "ACTIVE",
      },
    },
  ]);
  expect(screen.getByText(/1,234.50/)).toBeVisible();
  expect(screen.getByRole("progressbar")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Hide amounts" }));
  expect(screen.queryByRole("progressbar")).toBeNull();
  expect(screen.queryByText(/1,234.50/)).toBeNull();
  expect(screen.queryByRole("button", { name: "Use money" })).toBeNull();
});

const contributor = {
  userId: adminId,
  displayName: "Alex",
  accountDeleted: false,
  reserved: "51.00",
  used: "0.00",
  committed: "0.00",
  deposits: 51,
};
const funded: ApiSchemas["HouseholdGoal"] = {
  id: memberId,
  name: "Trip",
  target: "100.00",
  targetDate: null,
  canEdit: true,
  status: "ACTIVE",
  reserved: "51.00",
  used: "0.00",
  committed: "0.00",
  progress: "51.00",
  spendable: "51.00",
  contributions: [contributor],
};

it("keeps member totals and percentages independent of paged history and shows the household goal limit", async () => {
  const calls: (string | null)[] = [];
  const former = {
    ...contributor,
    userId: memberId,
    displayName: "",
    accountDeleted: true,
    reserved: "0.00",
    deposits: 1,
  };
  await show(
    household,
    false,
    () =>
      Response.json({
        name: "FREE",
        version: 1,
        enforced: true,
        usage: [{ resource: "goals", used: 4, limit: 4 }],
      }),
    [{ ...funded, contributions: [contributor, former] }],
    (cursor) => {
      calls.push(cursor);
      const row = {
        userId: adminId,
        displayName: "Alex",
        accountDeleted: false,
        date: "2026-11-30",
        amount: "1.00",
        reserved: "1.00",
        committed: "0.00",
        used: "0.00",
      };
      return Response.json(
        cursor
          ? {
              contributions: [
                { ...row, date: "2026-01-01" },
                {
                  ...row,
                  userId: memberId,
                  displayName: "",
                  accountDeleted: true,
                  reserved: "0.00",
                },
              ],
              nextCursor: null,
            }
          : {
              contributions: Array.from({ length: 50 }, () => row),
              nextCursor: "page2",
            },
      );
    },
  );
  fireEvent.click(await screen.findByRole("link", { name: "View all goals" }));
  expect(await screen.findByText("Deleted account")).toBeVisible();
  expect(await screen.findByText(/4 \/ 4/)).toBeVisible();
  const summary = screen.getByText("Alex").closest("summary")!;
  expect(summary).toHaveTextContent("51.00");
  expect(summary).toHaveTextContent("100%");
  expect(calls).toEqual([]);
  fireEvent.click(summary);
  fireEvent.click(await screen.findByRole("button", { name: "Load more" }));
  await waitFor(() =>
    expect(screen.queryByRole("button", { name: "Load more" })).toBeNull(),
  );
  expect(calls).toEqual([null, "page2"]);
  expect(summary.parentElement?.querySelectorAll("time")).toHaveLength(51);
  expect(summary).toHaveTextContent("51.00");
  expect(summary).toHaveTextContent("100%");
});
it("explains insufficient cash when paying from a household goal", async () => {
  await show(household, false, undefined, [funded]);
  fireEvent.click(await screen.findByRole("link", { name: "View all goals" }));
  fireEvent.click(await screen.findByRole("button", { name: "Use money" }));
  const dialog = within(screen.getByRole("dialog"));
  await dialog.findByRole("option", { name: "Wallet" });
  await dialog.findByRole("option", { name: "Trip" });
  fireEvent.change(dialog.getByLabelText("Account or card"), {
    target: { value: personalId },
  });
  fireEvent.change(dialog.getByLabelText("Your category"), {
    target: { value: adminId },
  });
  fireEvent.change(dialog.getByLabelText("Amount (USD)"), {
    target: { value: "10" },
  });
  const pay = dialog.getByRole("button", { name: "Use money" });
  await waitFor(() => expect(pay).toBeEnabled());
  fireEvent.click(pay);
  expect(
    await dialog.findByText(
      "That account doesn’t have enough cash for this payment.",
    ),
  ).toBeVisible();
  expect(dialog.queryByText("PRIVATE")).toBeNull();
});

it("only offers demotion with a second admin and keeps the demoted person in the household", async () => {
  const { writes } = await show(household);
  const promote = await screen.findByRole("button", {
    name: "Make admin · Sam",
  });
  expect(screen.queryByRole("button", { name: /Remove as admin/ })).toBeNull();
  fireEvent.click(promote);
  fireEvent.click(
    within(screen.getByRole("dialog")).getByRole("button", {
      name: "Make admin",
    }),
  );
  const demote = await screen.findByRole("button", {
    name: "Remove as admin · Sam",
  });
  expect(
    screen.getByRole("button", { name: "Remove as admin · Alex" }),
  ).toBeVisible();
  fireEvent.click(demote);
  const dialog = within(
    screen.getByRole("dialog", { name: "Remove as admin" }),
  );
  expect(
    dialog.getByText("Sam will stay in the household as a member."),
  ).toBeVisible();
  fireEvent.click(dialog.getByRole("button", { name: "Remove as admin" }));
  expect(
    await screen.findByRole("button", { name: "Make admin · Sam" }),
  ).toBeVisible();
  expect(screen.queryByRole("button", { name: /Remove as admin/ })).toBeNull();
  expect(writes.map((w) => w.body)).toEqual([
    { role: "ADMIN" },
    { role: "MEMBER" },
  ]);
});
