import { MovementEvent } from "./movement-event";
import { ExpenseLinks } from "../shared-expenses";
import { useSharedExpense } from "../../lib/queries/shared-expenses";
import { reverseMovement } from "../../lib/commands/movements";
import { useMovementDetail } from "../../lib/queries/transactions";
import {
  useWriteMutation,
  type useSubmission,
} from "../../lib/use-write-mutation";
import { errorMessage } from "../../lib/errors";
import { personalWrite } from "../../lib/idempotent-write";
import { invalidateSpaceFinance } from "../../lib/queries/finance";
import { useMoneyFormat } from "../../lib/privacy";
import { Link } from "@tanstack/react-router";
import { ApiError } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { RetryWait, type useRetryWait } from "../../lib/retry-wait";
import { useQueryClient } from "@tanstack/react-query";
import { Alert, Button, Icon } from "@amuniva/ui";
import { useEffect, useRef, useState } from "react";
import type { ReactNode } from "react";
import { formatDate, usdMinor } from "../../lib/format";
import { useI18n } from "../../lib/i18n";
import { useIsHouseholdMember } from "../../lib/queries/spaces";
import { QueryState } from "../finance";
import { EditMovement } from "./edit-movement";
import type { Movement, MovementEffect } from "./activity";

export default function MovementDetail({
  spaceId,
  id,
  timeZone,
  summary,
  category,
  label,
  obligationPayment,
  categories,
  isAccountActive,
  amount,
  effect,
  onSelect,
  onReversed,
  reversing,
  retryWait,
  editWait,
}: {
  spaceId: string;
  id: string;
  timeZone: string;
  summary: (movement: Movement) => string;
  category: (movement: Movement) => string | undefined;
  label: (movement: Movement) => string;
  obligationPayment: (movement: Movement) => string | undefined;
  categories: ApiSchemas["Category"][] | undefined;
  isAccountActive: (id: string) => boolean;
  amount: (movement: Movement) => ReactNode;
  effect: (movement: Movement) => MovementEffect;
  onSelect: (id: string) => void;
  onReversed: () => void;
  reversing: ReturnType<typeof useSubmission>;
  retryWait: ReturnType<typeof useRetryWait>;
  editWait: ReturnType<typeof useRetryWait>;
}) {
  const { t, locale } = useI18n();
  const transactionId = id;
  const { hidden, renderMoney, moneyText } = useMoneyFormat();
  const client = useQueryClient();
  const [editing, setEditing] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const focusReverse = useRef(false);
  const confirmation = useRef<HTMLParagraphElement>(null);
  useEffect(() => {
    if (confirming) confirmation.current?.focus();
  }, [confirming]);
  const [reversed, setReversed] = useState(false);
  const detail = useMovementDetail(spaceId, id);
  const reversal = useWriteMutation({
    mutationFn: () =>
      personalWrite(
        client,
        spaceId,
        `reversal:${id}`,
        { transactionId },
        async (key) => reverseMovement(spaceId, transactionId, key),
      ),
    onError: retryWait.block,
    onSettled: reversing.finish,
    onSuccess: async () => {
      await invalidateSpaceFinance(client, spaceId);
      setConfirming(false);
      setReversed(true);
      onReversed();
    },
  });
  const movement = detail.data;
  const goalUse = movement?.goalUse;
  const reactivateAccount = goalUse
    ? t.goalUseReactivateAccount.replace("{name}", () => goalUse.accountName)
    : t.adjustmentArchived;
  const reactivateGoal = goalUse
    ? t.goalUseReactivateGoal.replace("{name}", () => goalUse.goalName)
    : t.goalUseReactivateBeforeReversal;
  const sharedMember = useIsHouseholdMember(
    movement?.sharedExpense?.householdId,
  );
  const shared = useSharedExpense(
    sharedMember.isSuccess && sharedMember.data
      ? movement?.sharedExpense?.householdId
      : undefined,
    movement?.sharedExpense?.expenseId ?? "",
  );
  const editable =
    movement &&
    !movement.reversedBy &&
    !movement.sharedExpense &&
    movement.type !== "REVERSAL" &&
    movement.type !== "ADJUSTMENT" &&
    movement.type !== "LOAN_PAYMENT" &&
    movement.type !== "LOAN_DISBURSEMENT" &&
    movement.type !== "RECEIVABLE_COLLECTION" &&
    !reversed &&
    movement.accountId !== null &&
    isAccountActive(movement.accountId) &&
    (!movement.counterAccountId || isAccountActive(movement.counterAccountId));
  const code =
    reversal.error instanceof ApiError ? reversal.error.code : undefined;
  function reversalError() {
    switch (code) {
      case "ALREADY_REVERSED":
        return t.alreadyReversed;
      case "NOT_REVERSIBLE":
        return t.notReversible;
      case "INSUFFICIENT_CASH":
        return t.insufficientCash;
      case "RECEIVABLE_OVERPAYMENT":
        return t.reversalOverpayment;
      case "ACCOUNT_ARCHIVED":
        return reactivateAccount;
      case "GOAL_STATE_CONFLICT":
        return reactivateGoal;
      case "INSUFFICIENT_AVAILABLE":
        return t.goalUseReversalInsufficient;
      default:
        return t[errorMessage(reversal.error)];
    }
  }
  return (
    <>
      <QueryState query={detail} layout="card" />
      {movement && (
        <>
          <header className="movement-receipt">
            <h3
              className={`finance-money finance-${effect(movement).toLowerCase()}`}
            >
              {label(movement)} <span className="visually-hidden">·</span>{" "}
              <span>{amount(movement)}</span>
            </h3>
            <p>
              {summary(movement)}
              {category(movement) ? ` · ${category(movement)}` : ""}
            </p>
          </header>
          <dl className="movement-dates">
            <div>
              <dt>{t.effectiveDate}</dt>
              <dd>
                <time dateTime={movement.effectiveDate}>
                  {formatDate(
                    new Date(movement.effectiveDate + "T00:00:00Z"),
                    locale,
                    "UTC",
                  )}
                </time>
              </dd>
            </div>
            <div>
              <dt>{t.movementRecorded}</dt>
              <dd>
                <time dateTime={movement.createdAt}>
                  {formatDate(new Date(movement.createdAt), locale, timeZone)}
                </time>
              </dd>
            </div>
          </dl>
          {!editing && !confirming && (
            <MovementEvent
              key={movement.id}
              spaceId={spaceId}
              movement={movement}
            />
          )}
          {movement.obligationPayment && <p>{obligationPayment(movement)}</p>}
          {movement.sharedExpense && <p>{t.sharedExpenseNote}</p>}
          {movement.sharedExpense &&
            sharedMember.isSuccess &&
            sharedMember.data && (
              <p>
                <Link
                  className="movement-related"
                  to="/app/household/expenses/$expenseId"
                  params={{ expenseId: movement.sharedExpense.expenseId }}
                >
                  <Icon name="link" /> {t.sharedExpenseFromMovement}
                </Link>
                {shared.data && <ExpenseLinks expense={shared.data} />}
              </p>
            )}
          {!hidden && movement.description && <p>{movement.description}</p>}
          {!hidden && movement.installmentPlan && (
            <section
              className="loan-breakdown"
              aria-label={t.installmentPlanLabel}
            >
              <p className="loan-breakdown__title">{t.installmentPlanLabel}</p>
              <p>
                <span className="finance-badge">
                  {t.installmentBadge
                    .replace(
                      "{paid}",
                      String(movement.installmentPlan.paidInstallments),
                    )
                    .replace(
                      "{count}",
                      String(movement.installmentPlan.installments),
                    )}
                </span>{" "}
                ·{" "}
                {renderMoney(
                  usdMinor(movement.installmentPlan.installment).toString(),
                  locale,
                  movement.currency,
                )}
              </p>
            </section>
          )}
          {movement.loanPayment && (
            <section
              className="receivable-breakdown"
              aria-label={
                movement.type === "REVERSAL"
                  ? t.loanReversalAdjustments
                  : t.loanPaymentBreakdown
              }
            >
              <p className="receivable-breakdown__title">
                {movement.type === "REVERSAL"
                  ? t.loanReversalAdjustments
                  : t.loanPaymentBreakdown}
              </p>
              <dl>
                {(
                  [
                    ["loanPrincipal", movement.loanPayment.principal],
                    ["loanInterest", movement.loanPayment.interest],
                    ["loanFees", movement.loanPayment.fees],
                  ] as const
                ).map(([label, value]) => {
                  const minor = usdMinor(value);
                  const adjusted =
                    movement.type === "REVERSAL" ? -minor : minor;
                  return (
                    <div key={label}>
                      <dt>{t[label]}</dt>
                      <dd>
                        {renderMoney(
                          adjusted.toString(),
                          locale,
                          movement.currency,
                        )}
                      </dd>
                    </div>
                  );
                })}
              </dl>
            </section>
          )}
          {movement.receivableCollection && (
            <section
              className="receivable-breakdown"
              aria-label={
                movement.type === "REVERSAL"
                  ? t.receivableReversalAdjustments
                  : t.receivableCollectionBreakdown
              }
            >
              <p className="receivable-breakdown__title">
                {movement.type === "REVERSAL"
                  ? t.receivableReversalAdjustments
                  : t.receivableCollectionBreakdown}
              </p>
              <dl>
                {(
                  [
                    [
                      "receivablePrincipal",
                      movement.receivableCollection.principal,
                    ],
                    [
                      "receivableInterest",
                      movement.receivableCollection.interest,
                    ],
                  ] as const
                ).map(([key, value]) => {
                  const minor = usdMinor(value);
                  const adjusted =
                    movement.type === "REVERSAL" ? -minor : minor;
                  return (
                    <div key={key}>
                      <dt>{t[key]}</dt>
                      <dd>
                        {renderMoney(
                          adjusted.toString(),
                          locale,
                          movement.currency,
                        )}
                      </dd>
                    </div>
                  );
                })}
              </dl>
            </section>
          )}
          {movement.reversalOf && (
            <Button
              variant="secondary"
              icon="link"
              onClick={() => onSelect(movement.reversalOf!)}
            >
              {t.reversalOf}
            </Button>
          )}
          {movement.reversedBy && (
            <Button
              variant="secondary"
              icon="link"
              onClick={() => onSelect(movement.reversedBy!)}
            >
              {t.reversedBy}
            </Button>
          )}
          <Alert>
            {reversal.isError && !retryWait.wait ? reversalError() : undefined}
          </Alert>
          <RetryWait wait={retryWait.wait} />
          <Alert tone="success">
            {reversed ? t.reversedSuccess : undefined}
          </Alert>
          {editable && !confirming && (
            <Button
              variant="secondary"
              icon="edit"
              onClick={() => setEditing(true)}
            >
              {t.editMovement}
            </Button>
          )}
          {editing && (
            <EditMovement
              spaceId={spaceId}
              movement={movement}
              categories={categories}
              wait={editWait}
              onClose={() => setEditing(false)}
              onReverse={() => {
                setEditing(false);
                setConfirming(true);
              }}
            />
          )}
          {!movement.reversedBy &&
            !movement.sharedExpense &&
            movement.type !== "REVERSAL" &&
            !reversed &&
            (confirming ? (
              <div className="finance-form reversal-confirmation">
                <p role="status" tabIndex={-1} ref={confirmation}>
                  <Icon name="alert" />
                  {goalUse
                    ? t.goalUseConfirmReverse
                        .replace(
                          "{amount}",
                          moneyText(
                            usdMinor(goalUse.amount).toString(),
                            locale,
                            movement.currency,
                          ),
                        )
                        .replace("{goal}", () => goalUse.goalName)
                    : t.confirmReverse}
                </p>
                {goalUse?.accountArchived && <p>{reactivateAccount}</p>}
                {goalUse?.goalArchived && <p>{reactivateGoal}</p>}
                <Button
                  variant="danger"
                  busy={reversing.busy}
                  disabled={retryWait.blocked}
                  onClick={() => {
                    if (retryWait.blocked || !reversing.begin()) return;
                    retryWait.clear();
                    reversal.mutate();
                  }}
                >
                  {t.confirm}
                </Button>
                <Button
                  variant="secondary"
                  disabled={reversing.busy}
                  onClick={() => {
                    focusReverse.current = true;
                    setConfirming(false);
                  }}
                >
                  {t.cancel}
                </Button>
              </div>
            ) : (
              <Button
                variant="secondary"
                ref={(node) => {
                  if (node && focusReverse.current) {
                    focusReverse.current = false;
                    node.focus();
                  }
                }}
                icon="reverse"
                onClick={() => setConfirming(true)}
              >
                {t.reverse}
              </Button>
            ))}
        </>
      )}
    </>
  );
}
