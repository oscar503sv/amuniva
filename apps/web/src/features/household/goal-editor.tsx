import { Alert, Button, Field, Select, type DialogHandle } from "@amuniva/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useId, useRef, useState, type FormEvent } from "react";
import { useI18n } from "../../lib/i18n";
import { householdGoalsCopy } from "../../lib/catalogs/household-goals";
import { useMoneyFormat } from "../../lib/privacy";
import { moneyStringToMinor, parseAmountToMinor } from "../../lib/money";
import {
  useMyHomeFunds,
  type HomeGoal,
  homeGoalsKey,
} from "../../lib/queries/household-goals";
import {
  writeHomeGoal,
  type HomeCommand,
} from "../../lib/commands/household-goals";
import { spacePlanKey } from "../../lib/queries/plan";
import {
  invalidateSharedExpenses,
  sharedExpenseError,
} from "../../lib/commands/shared-expenses";
import { useDefaultSplit } from "../../lib/queries/shared-expenses";
import { MemberMark } from "../../layout/member-mark";
import type { HouseholdContext } from "../shared-expenses";
import { previewGoalUse } from "./goal-shares";

import { useAccounts } from "../../lib/queries/accounts";
import { useCategories } from "../../lib/queries/categories";
import { invalidateSpaceFinance } from "../../lib/queries/finance";
import { useWriteMutation } from "../../lib/use-write-mutation";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { RequestError } from "../../lib/request-error";
import { goalError } from "../../lib/commands/goals";
import { FinanceDialog, FinanceDialogActions, QueryState } from "../finance";

export type Action =
  | { kind: "create"; goal?: undefined }
  | {
      kind: "edit" | "add" | "withdraw" | "pay" | "archive" | "restore";
      goal: HomeGoal;
    };

export function GoalEditor({
  action,
  home,
  spaceId,
  today,
  members,
  onClose,
  onSaved,
}: {
  action: Action;
  home: string;
  spaceId: string;
  today: string;
  members: HouseholdContext["members"];
  onClose: () => void;
  onSaved: () => void;
}) {
  const { t, locale } = useI18n();
  const copy = householdGoalsCopy[locale];
  const { kind, goal } = action;
  const title = {
    create: t.goalNew,
    edit: t.goalEdit,
    archive: t.goalArchive,
    restore: t.goalReactivate,
    add: copy.add,
    withdraw: copy.withdraw,
    pay: t.goalUseAction,
  }[kind];
  const meta = kind === "create" || kind === "edit";
  const pay = kind === "pay";
  const [input, setInput] = useState("");
  const rule = useDefaultSplit(pay ? home : undefined);
  const amountEntered = parseAmountToMinor(input.trim());
  const preview =
    pay && rule.data && amountEntered.ok
      ? previewGoalUse(goal, members, rule.data, amountEntered.minor)
      : null;
  const funding = pay || kind === "add" || kind === "withdraw";
  const accounts = useAccounts(spaceId, "ACTIVE", funding);
  const categories = useCategories(pay ? spaceId : undefined, "EXPENSE");
  const mine = useMyHomeFunds(spaceId);
  const eligible =
    accounts.data?.filter((a) =>
      pay
        ? ["BANK", "CASH", "OTHER_ASSET", "CREDIT_CARD"].includes(a.type)
        : kind === "withdraw"
          ? mine.data?.some(
              (e) =>
                e.goalId === goal.id &&
                e.accountId === a.id &&
                e.reserved !== e.committed,
            )
          : a.earmarked != null,
    ) ?? [];
  const { hidden, moneyText, renderMoney } = useMoneyFormat();
  const [invalid, setInvalid] = useState(false);
  const ref = useRef<DialogHandle>(null);
  const form = useRef<HTMLFormElement>(null);
  const client = useQueryClient();
  const wait = useRetryWait();
  const accountId = useId();
  const categoryId = useId();
  const mutation = useWriteMutation({
    mutationFn: (c: HomeCommand) => writeHomeGoal(client, home, c),
    retry: false,
    onSuccess: async () => {
      if (pay) await invalidateSharedExpenses(client, home, "ledger");
      else
        await Promise.all([
          client.invalidateQueries({ queryKey: homeGoalsKey(home) }),
          funding && invalidateSpaceFinance(client, spaceId),
          !funding &&
            client.invalidateQueries({ queryKey: spacePlanKey(home) }),
        ]);
      onSaved();
      ref.current?.close();
    },
    onError: (error) => {
      wait.block(error);
      void client.invalidateQueries({ queryKey: homeGoalsKey(home) });
    },
  });
  const busy = mutation.isPending;
  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || wait.blocked) return;
    const data = new FormData(event.currentTarget);
    const value = (key: string) =>
      String(data.get(key) ?? "")
        .trim()
        .normalize("NFC");
    if (kind === "archive" || kind === "restore") {
      mutation.mutate({
        kind: "edit",
        goalId: goal.id,
        body: {
          name: goal.name,
          target: goal.target,
          targetDate: goal.targetDate ?? undefined,
          status: kind === "archive" ? "ARCHIVED" : "ACTIVE",
        },
      });
      return;
    }
    const amount = parseAmountToMinor(
      value("amount") || (hidden && meta && goal?.target) || "",
    );
    if (!amount.ok) {
      setInvalid(true);
      return;
    }
    if (kind === "create" || kind === "edit") {
      const body = {
        name: value("name"),
        target: amount.canonical,
        targetDate: value("date") || undefined,
        status: "ACTIVE" as const,
      };
      mutation.mutate(
        kind === "create"
          ? { kind: "create", body }
          : { kind: "edit", goalId: goal.id, body },
      );
      return;
    }
    if (
      pay &&
      (!preview || !amountEntered.ok || amountEntered.minor !== amount.minor)
    )
      return;
    const accountId = value("account");
    const date = value("date");
    mutation.mutate(
      kind === "pay"
        ? {
            kind: "pay",
            goalId: goal.id,
            body: {
              accountId,
              categoryId: value("category"),
              description: value("description"),
              totalMinor: amount.minor.toString(),
              expenseDate: date,
            },
          }
        : {
            kind: "fund",
            goalId: goal.id,
            body: {
              accountId,
              kind: kind === "withdraw" ? "WITHDRAWAL" : "CONTRIBUTION",
              amount: amount.canonical,
              contributionDate: date,
            },
          },
    );
  }
  return (
    <FinanceDialog
      title={title}
      ref={ref}
      closeDisabled={busy}
      onClose={onClose}
    >
      <form
        className="finance-form planning-form home-goal-editor"
        ref={form}
        onSubmit={submit}
        onChange={() => {
          setInvalid(false);
          if (mutation.error) mutation.reset();
        }}
      >
        {goal && <strong>{goal.name}</strong>}
        {kind === "archive" && (
          <p>
            {goal.reserved === "0.00"
              ? t.goalArchiveConfirm
              : t.goalHasEarmarks}
          </p>
        )}
        {meta && (
          <Field
            label={t.goalName}
            name="name"
            defaultValue={goal?.name}
            required
            maxLength={60}
          />
        )}
        {pay && (
          <>
            <p>{copy.payHint}</p>
            <Field
              label={t.sharedFormDescription}
              name="description"
              required
              defaultValue={goal.name}
              maxLength={500}
            />
          </>
        )}
        {funding && (
          <>
            <QueryState query={accounts} layout="list" />
            {accounts.isSuccess && eligible.length === 0 && (
              <p>{pay ? t.sharedFundingNoAccounts : t.goalNoAccounts}</p>
            )}
            <div className="ui-field">
              <label htmlFor={accountId}>
                {pay ? t.sharedFundingAccountLabel : t.account}
              </label>
              <Select id={accountId} name="account" required defaultValue="">
                <option value="">{t.accountPlaceholder}</option>
                {eligible.map((a) => {
                  const own = mine.data?.find(
                    (e) => e.goalId === goal?.id && e.accountId === a.id,
                  );
                  const free = own
                    ? BigInt(moneyStringToMinor(own.reserved)) -
                      BigInt(moneyStringToMinor(own.committed))
                    : 0n;
                  return (
                    <option key={a.id} value={a.id}>
                      {a.name}
                      {kind === "withdraw" &&
                        ` · ${moneyText(free.toString(), locale, "USD")}`}
                    </option>
                  );
                })}
              </Select>
            </div>
            {kind === "withdraw" && <p>{copy.blocked}</p>}
          </>
        )}
        {pay && (
          <>
            <QueryState query={categories} layout="list" />
            <div className="ui-field">
              <label htmlFor={categoryId}>{t.sharedCategoryLabel}</label>
              <Select id={categoryId} name="category" required defaultValue="">
                <option value="">{t.sharedCategoryPlaceholder}</option>
                {categories.data
                  ?.filter((c) => c.active)
                  .map((c) => (
                    <option value={c.id} key={c.id}>
                      {c.name}
                    </option>
                  ))}
              </Select>
            </div>
          </>
        )}
        {(meta || funding) && (
          <>
            <Field
              label={`${meta ? t.goalTarget : t.amount} (${t.usdCurrency})`}
              type={hidden ? "password" : "text"}
              name="amount"
              onChange={
                pay ? (e) => setInput(e.currentTarget.value) : undefined
              }
              inputMode="decimal"
              autoComplete="off"
              maxLength={32}
              required={!(hidden && kind === "edit")}
              defaultValue={meta && !hidden ? goal?.target : undefined}
              placeholder={
                hidden && kind === "edit" ? t.amountHidden : undefined
              }
            />
            <Field
              name="date"
              type="date"
              label={
                meta
                  ? t.goalTargetDate
                  : pay
                    ? t.sharedExpenseDate
                    : t.goalContributionDate
              }
              defaultValue={meta ? (goal?.targetDate ?? undefined) : today}
              required={funding}
              min={
                meta
                  ? goal?.targetDate && goal.targetDate < today
                    ? goal.targetDate
                    : today
                  : "1900-01-01"
              }
              max={funding ? today : "9999-12-31"}
            />
          </>
        )}
        {pay && (
          <>
            <QueryState query={rule} layout="summary" />
            <section className="home-use-preview" aria-live="polite">
              <h3>{t.sharedFormPreview}</h3>
              {preview ? (
                <>
                  <ul>
                    {preview.parts.map(({ member, amount }) => {
                      const name =
                        member.displayName || t.householdUnnamedMember;
                      return (
                        <li key={member.id}>
                          <MemberMark name={name} />
                          <span>
                            {name}
                            {member.isSelf && <small> · {t.sharedYou}</small>}
                          </span>
                          <strong>
                            {renderMoney(amount.toString(), locale, "USD")}
                          </strong>
                        </li>
                      );
                    })}
                  </ul>
                  {preview.excess > 0n && <p>{copy.excess}</p>}
                  <p>{copy.estimate}</p>
                </>
              ) : (
                <p>
                  {amountEntered.ok && rule.isSuccess
                    ? copy.refresh
                    : input
                      ? t.goalInvalidAmount
                      : copy.enter}
                </p>
              )}
            </section>
          </>
        )}
        <Alert>{invalid && t.goalInvalidAmount}</Alert>
        {mutation.error && !wait.blocked && (
          <RequestError
            error={mutation.error}
            fallback={
              pay
                ? sharedExpenseError(mutation.error)
                : goalError(mutation.error)
            }
            onRetry={() => form.current?.requestSubmit()}
            busy={busy}
          />
        )}
        <RetryWait wait={wait.wait} />
        <FinanceDialogActions>
          <Button
            type="submit"
            busy={busy}
            disabled={
              wait.blocked ||
              (pay && (!preview || !rule.isSuccess)) ||
              (funding && !eligible.length) ||
              (kind === "archive" && goal.reserved !== "0.00")
            }
          >
            {title}
          </Button>
        </FinanceDialogActions>
      </form>
    </FinanceDialog>
  );
}
