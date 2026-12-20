import { Alert, Button } from "@amuniva/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import type { FormEvent } from "react";
import { PrivateMovementNotice } from "../../layout/private-movement-notice";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import { useMoneyFormat } from "../../lib/privacy";
import { useHouseholdMembers } from "../../lib/queries/household-members";
import { usePersonalSpace } from "../../lib/queries/spaces";
import { useSharedExpense } from "../../lib/queries/shared-expenses";
import type { SharedExpenseCommand } from "../../lib/queries/shared-expenses";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { FinanceDialog, QueryState } from "../finance";
import { actionLabel, dangerActions } from "./expense-actions";
import type { ExpenseAction } from "./expense-actions";
import {
  commandSharedExpense,
  idempotencyReused,
  invalidateSharedExpenses,
  sharedExpenseError,
  useIdempotencyKeys,
} from "./commands";
import { CategoryField, FundingFields } from "./funding-fields";
import type { Funding } from "./register-form";

const titles: Record<ExpenseAction, Message> = {
  CONFIRM_PAYER: "sharedConfirmPayerTitle",
  REJECT_PAYER: "sharedRejectPayerTitle",
  ACCEPT: "sharedAcceptTitle",
  REJECT: "sharedRejectTitle",
  VOID: "sharedVoidTitle",
  CONFIRM_VOID: "sharedConfirmVoidTitle",
};

// One dialog for every household command. Payer confirmation asks for the
// funding source and, when the payer's own share is positive, a category;
// accepting a share asks for a category. Both land in the actor's personal
// space, so the private-space notice appears next to those choices.
export function ExpenseActionDialog({
  spaceId,
  expenseId,
  action,
  onClose,
  onDone,
}: {
  spaceId: string;
  expenseId: string;
  action: ExpenseAction;
  onClose: () => void;
  onDone?: () => void;
}) {
  const { t, locale } = useI18n();
  const { moneyText } = useMoneyFormat();
  const client = useQueryClient();
  const retry = useRetryWait();
  const keys = useIdempotencyKeys();
  const expense = useSharedExpense(spaceId, expenseId);
  const members = useHouseholdMembers(spaceId);
  const personal = usePersonalSpace();
  const [funding, setFunding] = useState<Funding>("ACCOUNT");
  const [accountId, setAccountId] = useState("");
  const [categoryId, setCategoryId] = useState("");
  const [submitted, setSubmitted] = useState(false);

  const selfId = members.data?.find(({ isSelf }) => isSelf)?.id;
  const ownShare =
    expense.data?.allocations.find(({ userId }) => userId === selfId)
      ?.amountMinor ?? "0";
  const ownPositive = BigInt(ownShare) > 0n;
  const needsFunding = action === "CONFIRM_PAYER";
  const needsCategory =
    action === "ACCEPT" ||
    (action === "CONFIRM_PAYER" && funding === "ACCOUNT" && ownPositive);
  const personalSpaceId = personal.data?.id;

  const mutation = useMutation({
    mutationFn: (body: SharedExpenseCommand) =>
      commandSharedExpense(
        spaceId,
        expenseId,
        keys.keyFor([spaceId, expenseId, body]),
        body,
      ),
    retry: false,
    onSuccess: async (_, body) => {
      keys.forget([spaceId, expenseId, body]);
      await invalidateSharedExpenses(client, spaceId);
      onDone?.();
      onClose();
    },
    onError: (error, body) => {
      retry.block(error);
      if (idempotencyReused(error)) keys.forget([spaceId, expenseId, body]);
      // A stale view (state changed, resource gone, no longer allowed)
      // refreshes so the actions shown match reality.
      void invalidateSharedExpenses(client, spaceId);
    },
  });

  const missingAccount =
    needsFunding && funding === "ACCOUNT" && accountId === "";
  const missingCategory = needsCategory && categoryId === "";

  function buildBody(): SharedExpenseCommand | undefined {
    if (action === "CONFIRM_PAYER") {
      if (funding === "EXTERNAL") return { action, externalPayment: true };
      if (missingAccount || missingCategory) return;
      return {
        action,
        externalPayment: false,
        accountId,
        ...(needsCategory && { categoryId }),
      };
    }
    if (action === "ACCEPT")
      return missingCategory ? undefined : { action, categoryId };
    return { action };
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setSubmitted(true);
    if (mutation.isPending || retry.blocked) return;
    const body = buildBody();
    if (!body) return;
    retry.clear();
    mutation.mutate(body);
  }

  const total = expense.data ? moneyText(expense.data.totalMinor, locale) : "";
  const body = (
    {
      CONFIRM_PAYER: t.sharedConfirmPayerBody.replace("{total}", total),
      REJECT_PAYER: t.sharedRejectPayerBody,
      ACCEPT: t.sharedAcceptBody.replace(
        "{amount}",
        moneyText(ownShare, locale),
      ),
      REJECT: t.sharedRejectBody,
      VOID: t.sharedVoidBody,
      CONFIRM_VOID: ownPositive
        ? t.sharedConfirmVoidBody.replace(
            "{amount}",
            moneyText(ownShare, locale),
          )
        : t.sharedConfirmVoidNoAmount,
    } satisfies Record<ExpenseAction, string>
  )[action];

  const ready = expense.isSuccess && members.isSuccess;
  const apiError = mutation.isError
    ? sharedExpenseError(mutation.error)
    : undefined;
  const busy = mutation.isPending;

  return (
    <FinanceDialog
      title={t[titles[action]]}
      onClose={onClose}
      closeDisabled={busy}
    >
      <QueryState query={expense} />
      <QueryState query={members} />
      {ready && (
        <form
          className="shared-form"
          noValidate
          onSubmit={submit}
          aria-busy={busy || undefined}
        >
          <p>
            <strong>{expense.data.description}</strong>
          </p>
          <p>{body}</p>
          {needsFunding && personalSpaceId && (
            <FundingFields
              personalSpaceId={personalSpaceId}
              funding={funding}
              accountId={accountId}
              categoryId={categoryId}
              needsCategory={needsCategory}
              disabled={busy}
              errors={{
                account:
                  submitted && missingAccount ? "sharedErrAccount" : undefined,
                category:
                  submitted && missingCategory
                    ? "sharedErrCategory"
                    : undefined,
              }}
              onChange={(change) => {
                if (change.funding !== undefined) setFunding(change.funding);
                if (change.accountId !== undefined)
                  setAccountId(change.accountId);
                if (change.categoryId !== undefined)
                  setCategoryId(change.categoryId);
                mutation.reset();
              }}
            />
          )}
          {action === "ACCEPT" && personalSpaceId && <PrivateMovementNotice />}
          {action === "ACCEPT" && personalSpaceId && (
            <CategoryField
              personalSpaceId={personalSpaceId}
              value={categoryId}
              disabled={busy}
              error={
                submitted && missingCategory ? "sharedErrCategory" : undefined
              }
              onChange={(value) => {
                setCategoryId(value);
                mutation.reset();
              }}
            />
          )}
          <Alert>{apiError && t[apiError]}</Alert>
          <RetryWait wait={retry.wait} />
          <Button
            type="submit"
            variant={dangerActions.has(action) ? "danger" : "primary"}
            busy={busy}
            disabled={retry.blocked}
          >
            {t[actionLabel[action]]}
          </Button>
        </form>
      )}
    </FinanceDialog>
  );
}
