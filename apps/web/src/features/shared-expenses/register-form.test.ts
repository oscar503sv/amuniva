import { describe, expect, it } from "vitest";
import type { HouseholdMember } from "../../lib/queries/household-members";
import { evaluateForm, initialFormState } from "./register-form";
import type { FormState } from "./register-form";

const alex = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a2";
const sam = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a3";
const kim = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a4";
const today = "2026-12-19";

const members: HouseholdMember[] = [
  member(alex, "Alex", "2026-12-01T00:00:00Z", true),
  member(sam, "Sam", "2026-12-02T00:00:00Z", false),
  member(kim, "Kim", "2026-12-03T00:00:00Z", false),
];

function member(
  id: string,
  displayName: string,
  joinedAt: string,
  isSelf: boolean,
): HouseholdMember {
  return { id, displayName, role: "MEMBER", joinedAt, isSelf };
}

const base: FormState = {
  description: "Groceries",
  amount: "1.01",
  date: today,
  payerId: alex,
  method: "EQUAL",
  selected: [alex, sam, kim],
  values: {},
  funding: "EXTERNAL",
  accountId: "",
  categoryId: "",
};

const run = (state: Partial<FormState>) =>
  evaluateForm({ ...base, ...state }, { selfId: alex, members, today });

describe("initialFormState", () => {
  it("defaults to equal shares among every active member", () => {
    const state = initialFormState({
      rule: { splitMethod: "EQUAL", weights: [] },
      members,
      selfId: alex,
      today,
    });
    expect(state).toMatchObject({
      method: "EQUAL",
      payerId: alex,
      date: today,
      selected: [alex, sam, kim],
    });
  });

  it("preloads the household percent rule", () => {
    const state = initialFormState({
      rule: {
        splitMethod: "PERCENT",
        weights: [
          { userId: alex, basisPoints: 6000 },
          { userId: sam, basisPoints: 4000 },
        ],
      },
      members,
      selfId: alex,
      today,
    });
    expect(state.method).toBe("PERCENT");
    expect(state.selected).toEqual([alex, sam]);
    expect(state.values).toEqual({ [alex]: "60", [sam]: "40" });
  });
});

describe("evaluateForm", () => {
  it("splits cents deterministically and sends a payer-first remainder", () => {
    const result = run({});
    expect(result.valid).toBe(true);
    expect([...result.shares!.values()]).toEqual([34n, 34n, 33n]);
    expect(result.body).toEqual({
      payerId: alex,
      description: "Groceries",
      expenseDate: today,
      totalMinor: "101",
      splitMethod: "EQUAL",
      members: [{ userId: alex }, { userId: sam }, { userId: kim }],
      externalPayment: true,
    });
  });

  it("accepts civil dates back to 1900 but not earlier", () => {
    expect(run({ date: "1900-01-01" }).errors.date).toBeUndefined();
    expect(run({ date: "1899-12-31" }).errors.date).toBe(
      "sharedErrDateInvalid",
    );
  });

  it("rejects a future date", () => {
    const result = run({ date: "2026-12-20" });
    expect(result.errors.date).toBe("sharedErrDateFuture");
    expect(result.body).toBeNull();
  });

  it("rejects percentages that do not add up to 100", () => {
    const result = run({
      method: "PERCENT",
      selected: [alex, sam],
      values: { [alex]: "60", [sam]: "30" },
    });
    expect(result.errors.split).toBe("sharedErrPercentSum");
    expect(result.enteredSum).toBe(9000n);
    expect(result.valid).toBe(false);
  });

  it("sends percentages as integer basis points", () => {
    const result = run({
      method: "PERCENT",
      selected: [alex, sam],
      values: { [alex]: "33.33", [sam]: "66.67" },
    });
    expect(result.valid).toBe(true);
    expect(result.body?.members).toEqual([
      { userId: alex, basisPoints: 3333 },
      { userId: sam, basisPoints: 6667 },
    ]);
  });

  it("flags an unparsable percentage on the member", () => {
    const result = run({
      method: "PERCENT",
      selected: [alex, sam],
      values: { [alex]: "abc", [sam]: "50" },
    });
    expect(result.errors.values[alex]).toBe("sharedErrPercentFormat");
  });

  it("requires explicit amounts to add up to the total", () => {
    const wrong = run({
      method: "AMOUNTS",
      amount: "10.00",
      selected: [alex, sam],
      values: { [alex]: "4.00", [sam]: "5.00" },
    });
    expect(wrong.errors.split).toBe("sharedErrAmountsSum");
    expect(wrong.enteredSum).toBe(900n);

    const right = run({
      method: "AMOUNTS",
      amount: "10.00",
      selected: [alex, sam],
      values: { [alex]: "4.00", [sam]: "6.00" },
    });
    expect(right.valid).toBe(true);
    expect(right.body?.members).toEqual([
      { userId: alex, amountMinor: "400" },
      { userId: sam, amountMinor: "600" },
    ]);
  });

  it("rejects a zero explicit amount", () => {
    const result = run({
      method: "AMOUNTS",
      amount: "10.00",
      selected: [alex, sam],
      values: { [alex]: "0", [sam]: "10.00" },
    });
    expect(result.errors.values[alex]).toBe("sharedErrAmountsPositive");
  });

  it("needs an account and a category when the actor pays from an account", () => {
    const missing = run({ funding: "ACCOUNT" });
    expect(missing.errors.account).toBe("sharedErrAccount");

    const noCategory = run({ funding: "ACCOUNT", accountId: "acc-1" });
    expect(noCategory.needsCategory).toBe(true);
    expect(noCategory.errors.category).toBe("sharedErrCategory");

    const complete = run({
      funding: "ACCOUNT",
      accountId: "acc-1",
      categoryId: "cat-1",
    });
    expect(complete.valid).toBe(true);
    expect(complete.body).toMatchObject({
      externalPayment: false,
      accountId: "acc-1",
      categoryId: "cat-1",
    });
  });

  it("omits the category when the payer's own share is zero", () => {
    const result = run({
      funding: "ACCOUNT",
      accountId: "acc-1",
      categoryId: "stale",
      method: "PERCENT",
      selected: [alex, sam],
      values: { [alex]: "0", [sam]: "100" },
    });
    expect(result.needsCategory).toBe(false);
    expect(result.valid).toBe(true);
    expect(result.body).not.toHaveProperty("categoryId");
  });

  it("sends no funding when someone else paid", () => {
    const result = run({ payerId: sam, funding: "ACCOUNT" });
    expect(result.needsFunding).toBe(false);
    expect(result.valid).toBe(true);
    expect(result.body).not.toHaveProperty("externalPayment");
    expect(result.body).not.toHaveProperty("accountId");
  });

  it("requires at least one participant and a valid amount", () => {
    expect(run({ selected: [] }).errors.participants).toBe(
      "sharedErrParticipants",
    );
    expect(run({ amount: "0" }).errors.amount).toBe("sharedErrAmount");
    expect(run({ description: "   " }).errors.description).toBe(
      "sharedErrDescription",
    );
  });
});
