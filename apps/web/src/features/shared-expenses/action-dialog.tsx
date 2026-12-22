import { householdGoalsCopy } from "../../lib/catalogs/household-goals";
import { type DialogHandle, Alert, Button } from "@amuniva/ui";
import { useWriteMutation } from "../../lib/use-write-mutation";
import { useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import type { FormEvent } from "react";
import { PrivateMovementNotice } from "../../layout/private-movement-notice";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import { useMoneyFormat } from "../../lib/privacy";
import { useHouseholdMembers } from "../../lib/queries/household-members";
import { useHouseholdSpace, usePersonalSpace } from "../../lib/queries/spaces";
import { useSharedExpense } from "../../lib/queries/shared-expenses";
import type { SharedExpenseCommand } from "../../lib/queries/shared-expenses";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { FinanceDialogActions, FinanceDialog, QueryState } from "../finance";
import {
  actionLabel,
  availableActions,
  dangerActions,
} from "./expense-actions";
import type { ExpenseAction } from "./expense-actions";
import {
  commandSharedExpense,
  commandTarget,
  serverFieldErrors,
  commandImpact,
  invalidateSharedExpenses,
  sharedExpenseError,
  useIdempotentExpenseWrite,
} from "../../lib/commands/shared-expenses";
import {
  CategoryField,
  FundingFields,
  useFundingAccounts,
} from "./funding-fields";

const titles: Record<ExpenseAction, Message> = {
  CONFIRM_PAYER: "sharedConfirmPayerTitle",
  REJECT_PAYER: "sharedRejectPayerTitle",
  ACCEPT_EDIT: "sharedEditAccept",
  REJECT_EDIT: "sharedEditReject",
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
  const dialogRef = useRef<DialogHandle>(null);
  const { t, locale } = useI18n();
  const { moneyText } = useMoneyFormat();
  const client = useQueryClient();
  const retry = useRetryWait();
  const household = useHouseholdSpace();
  const authorized = household.data?.id === spaceId;
  const expense = useSharedExpense(authorized ? spaceId : undefined, expenseId);
  const members = useHouseholdMembers(authorized ? spaceId : undefined);
  const personal = usePersonalSpace();
  const [accountId, setAccountId] = useState("");
  const [categoryId, setCategoryId] = useState("");
  const [submitted, setSubmitted] = useState(false);

  const selfId = members.data?.find(({ isSelf }) => isSelf)?.id;
  const submitExpenseWrite = useIdempotentExpenseWrite(selfId, spaceId);
  const target = commandTarget(expenseId, action);
  const allocation = expense.data?.allocations.find(
    ({ userId }) => userId === selfId,
  );
  const ownShare = allocation?.amountMinor ?? "0";
  const ownPositive = BigInt(ownShare) > 0n;
  const adjustment = expense.data?.deltaMinor;
  const signedShare = allocation?.allocationDeltaMinor ?? ownShare;
  const accepting = action === "ACCEPT" || action === "ACCEPT_EDIT";
  const needsFunding = action === "CONFIRM_PAYER";
  const needsCategory =
    accepting || (action === "CONFIRM_PAYER" && ownPositive);
  const personalSpaceId = personal.data?.id;
  // Paying always uses one of the actor's own accounts: without an eligible
  // one the confirmation cannot be sent.
  const noAccounts = useFundingAccounts(
    needsFunding ? personalSpaceId : undefined,
  ).empty;

  const mutation = useWriteMutation({
    mutationFn: (body: SharedExpenseCommand) =>
      submitExpenseWrite(target, body, (key) =>
        commandSharedExpense(spaceId, expenseId, key, body),
      ),
    retry: false,
    onSuccess: async () => {
      await invalidateSharedExpenses(client, spaceId, commandImpact(action));
      onDone?.();
      dialogRef.current?.close();
    },
    onError: (error) => {
      retry.block(error);
      // A stale view (state changed, resource gone, no longer allowed)
      // refreshes so the actions shown match reality.
      void invalidateSharedExpenses(client, spaceId, "ledger");
    },
  });

  const missingAccount = needsFunding && accountId === "";
  const missingCategory = needsCategory && categoryId === "";

  function buildBody(): SharedExpenseCommand | undefined {
    if (action === "CONFIRM_PAYER") {
      if (missingAccount || missingCategory) return;
      return {
        action,
        accountId,
        ...(needsCategory && { categoryId }),
      };
    }
    if (accepting) return missingCategory ? undefined : { action, categoryId };
    return { action };
  }

  // Revalidate against the freshest data: after a state conflict or any
  // refetch the action may no longer be allowed for this person.
  const unavailable =
    expense.isSuccess &&
    members.isSuccess &&
    !mutation.isPending &&
    !mutation.isSuccess &&
    !availableActions(expense.data, selfId).includes(action);

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setSubmitted(true);
    if (mutation.isPending || retry.blocked || unavailable) return;
    const body = buildBody();
    if (!body) return;
    retry.clear();
    mutation.mutate(body);
  }

  const total = expense.data
    ? moneyText(adjustment ?? expense.data.totalMinor, locale)
    : "";
  const body = (
    {
      CONFIRM_PAYER: t.sharedConfirmPayerBody.replace("{total}", total),
      REJECT_PAYER: t.sharedRejectPayerBody,
      ACCEPT: (expense.data?.adjustmentOf
        ? t.settlementAdjustInbox
        : t.sharedAcceptBody
      ).replace("{amount}", moneyText(signedShare, locale)),
      ACCEPT_EDIT:
        t.sharedAcceptBody.replace("{amount}", moneyText(signedShare, locale)) +
        " " +
        t.sharedEditRespond,
      REJECT_EDIT: t.sharedEditRejectHint,
      REJECT: t.sharedRejectBody,
      VOID: t.sharedVoidBody,
      CONFIRM_VOID: ownPositive
        ? t.sharedConfirmVoidBody.replace(
            "{amount}",
            moneyText(signedShare, locale),
          )
        : t.sharedConfirmVoidNoAmount,
    } satisfies Record<ExpenseAction, string>
  )[action];

  const ready = expense.isSuccess && members.isSuccess;
  const server = mutation.isError ? serverFieldErrors(mutation.error) : {};
  // The general notice is only for failures that no control can show.
  const apiError =
    mutation.isError && Object.keys(server).length === 0 && !unavailable
      ? sharedExpenseError(mutation.error)
      : undefined;
  const busy = mutation.isPending;

  if (!authorized) return null;
  return (
    <FinanceDialog
      ref={dialogRef}
      title={t[titles[action]]}
      onClose={onClose}
      closeDisabled={busy}
    >
      <QueryState query={expense} />
      <QueryState query={members} />
      {ready && (
        <form
          className="shared-form planning-form"
          noValidate
          onSubmit={submit}
          aria-busy={busy || undefined}
        >
          <p>
            <strong>{expense.data.description}</strong>
          </p>
          <p>{body}</p>
          {expense.data.goalName && (
            <p>
              {t.householdGoals} · {expense.data.goalName}
            </p>
          )}
          {accepting && expense.data.goalHeldMinor && (
            <p>
              {householdGoalsCopy[locale].release.replace(
                "{amount}",
                moneyText(expense.data.goalHeldMinor, locale),
              )}
            </p>
          )}
          {needsFunding && personalSpaceId && (
            <FundingFields
              personalSpaceId={personalSpaceId}
              accountId={accountId}
              categoryId={categoryId}
              needsCategory={needsCategory}
              disabled={busy}
              errors={{
                account:
                  submitted && missingAccount
                    ? "sharedErrAccount"
                    : server.account,
                category:
                  submitted && missingCategory
                    ? "sharedErrCategory"
                    : server.category,
              }}
              onChange={(change) => {
                if (change.accountId !== undefined)
                  setAccountId(change.accountId);
                if (change.categoryId !== undefined)
                  setCategoryId(change.categoryId);
                mutation.reset();
              }}
            />
          )}
          {accepting && personalSpaceId && <PrivateMovementNotice />}
          {accepting && personalSpaceId && (
            <CategoryField
              personalSpaceId={personalSpaceId}
              value={categoryId}
              disabled={busy}
              error={
                submitted && missingCategory
                  ? "sharedErrCategory"
                  : server.category
              }
              onChange={(value) => {
                setCategoryId(value);
                mutation.reset();
              }}
            />
          )}
          <Alert>
            {unavailable ? t.sharedActionUnavailable : apiError && t[apiError]}
          </Alert>
          <RetryWait wait={retry.wait} />
          <FinanceDialogActions>
            <Button
              type="submit"
              variant={dangerActions.has(action) ? "danger" : "primary"}
              busy={busy}
              disabled={retry.blocked || unavailable || noAccounts}
            >
              {t[actionLabel[action]]}
            </Button>
          </FinanceDialogActions>
        </form>
      )}
    </FinanceDialog>
  );
}
