import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, expect, it } from "vitest";
import {
  accountId,
  alex,
  expense,
  expenseId,
  failure,
  groceries,
  householdId,
  reads,
  root,
  sam,
  show,
} from "./shared-expenses.test-support";
const path = "/app/household/expenses/" + expenseId;
const own = expense({
  canEdit: true,
  payerId: alex,
  registeredById: alex,
  expenseDate: "2025-01-02",
  splitMethod: "PERCENT",
  allocations: expense().allocations.map((a) => ({
    ...a,
    basisPoints: a.userId === alex ? 2310 : 7690,
    status: a.userId === alex ? "PAYER" : "ACCEPTED",
  })),
});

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

it("prefills the stored split and retries the same edit key after a lost response", async () => {
  const writes = await show({
    path,
    expenses: [own],
    respond: (_, attempt) => {
      if (attempt === 1) throw new TypeError("connection lost");
      return failure(409, "SHARED_EXPENSE_REIMBURSEMENT_APPLIED");
    },
  });
  fireEvent.click(await screen.findByRole("button", { name: "Edit" }));
  const save = await screen.findByRole("button", { name: "Save changes" });
  const form = within(screen.getByRole("dialog"));
  expect(form.getByLabelText("Who paid?")).toBeDisabled();
  expect(form.getByLabelText("Sam’s percentage")).toHaveValue("76.9");
  expect(form.getByLabelText("Amount (USD)")).toHaveValue("100.01");
  await waitFor(() =>
    expect(form.getByLabelText("Your category")).toHaveValue(groceries),
  );
  expect(form.getByLabelText("Account or card")).toHaveValue(accountId);
  fireEvent.click(save);
  await form.findByText(/couldn’t reach|connection|network/i);
  fireEvent.click(save);
  await form.findByText(/A reimbursement has been applied/);
  expect(reads).not.toContain(root + "/event-budgets");
  expect(writes).toHaveLength(2);
  expect(writes[0]?.key).toBeTruthy();
  expect(writes[0]).toEqual(writes[1]);
  expect(writes[0]?.path).toBe(
    root + "/shared-expenses/" + expenseId + "/replacements",
  );
  expect(writes[0]?.body).toMatchObject({
    totalMinor: "10001",
    members: [
      { userId: alex, basisPoints: 2310 },
      { userId: sam, basisPoints: 7690 },
    ],
  });
});

it("keeps private funding out of the page when amounts are hidden", async () => {
  await show({ path, expenses: [own], hidden: true });
  await screen.findByText(/Show amounts to edit/);
  expect(screen.queryByRole("button", { name: "Edit" })).toBeNull();
  expect(reads.some((url) => url.endsWith("/funding"))).toBe(false);
});

it("shows only the combined response and rejects without a category", async () => {
  const replaces = "0193d88a-9e4b-7ade-9856-a9c7ba23e6ff";
  const changed = expense({ replaces });
  const writes = await show({
    path: "/app/household/inbox",
    expenses: [changed],
    inbox: [
      {
        action: "EDIT_RESPONSE",
        householdId,
        expenseId,
        replaces,
        description: changed.description,
        expenseDate: changed.expenseDate,
        payerId: sam,
        payerName: "Sam",
        displayName: "Sam",
        allocationMinor: "5001",
        totalMinor: "10001",
        previousAllocationMinor: "2200",
        previousTotalMinor: "4400",
        previousDescription: "First purchase",
        previousDate: "2025-01-01",
      },
    ],
  });
  await screen.findByText("Edited expense");
  expect(screen.getByText(/First purchase/)).toBeVisible();
  expect(screen.queryByRole("button", { name: "Accept my share" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Reject new share" }));
  const dialog = within(await screen.findByRole("dialog"));
  expect(dialog.queryByLabelText("Your category")).toBeNull();
  fireEvent.click(
    await dialog.findByRole("button", { name: "Reject new share" }),
  );
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0]?.body).toEqual({ action: "REJECT_EDIT" });
});

it("retries a pending payment with the same event and requires a new choice if archived", async () => {
  const id = "0193d88a-9e4b-7ade-9856-a9c7ba23e6ff";
  const writes = await show({
    path: "/app/household/expenses",
    events: [{ id, name: "Trip" }],
    respond: (_, attempt) => {
      if (attempt === 1) throw new TypeError("connection lost");
      if (attempt === 2) return failure(409, "EVENT_BUDGET_ARCHIVED");
    },
  });
  const open = await screen.findByRole("button", { name: "Add expense" });
  await waitFor(() => expect(open).toBeEnabled());
  fireEvent.click(open);
  const form = within(
    await screen.findByRole("dialog", { name: "Add expense" }),
  );
  fireEvent.change(form.getByLabelText("Description"), {
    target: { value: "Dinner" },
  });
  fireEvent.change(form.getByLabelText("Amount (USD)"), {
    target: { value: "10.00" },
  });
  fireEvent.change(form.getByLabelText("Who paid?"), {
    target: { value: sam },
  });
  const select = await form.findByRole("combobox", {
    name: "Event or project (optional)",
  });
  fireEvent.change(select, { target: { value: id } });
  const submit = form.getByRole("button", { name: "Add expense" });
  fireEvent.click(submit);
  await form.findByText(/couldn’t reach|connection|network/i);
  fireEvent.click(submit);
  await form.findByText(/event is no longer active/i);
  expect(submit).toBeDisabled();
  expect(writes[0]?.key).toBeTruthy();
  expect(writes[0]?.body).toMatchObject({ eventBudgetId: id, payerId: sam });
  expect(writes[0]).toEqual(writes[1]);
  fireEvent.change(select, { target: { value: "" } });
  fireEvent.click(submit);
  await waitFor(() => expect(writes).toHaveLength(3));
  expect(writes[2]?.body).not.toHaveProperty("eventBudgetId");
  expect(writes[2]?.body).not.toHaveProperty("accountId");
  expect(writes[2]?.key).not.toEqual(writes[0]?.key);
});
