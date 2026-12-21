import { useWriteMutation } from "../../lib/use-write-mutation";
import { errorMessage } from "../../lib/errors";
import { isLoanAccountType } from "../loans/form";
import { useSubmission } from "../../lib/use-write-mutation";
import { personalWrite } from "../../lib/idempotent-write";
import { invalidateSpaceFinance } from "../../lib/queries/finance";
import { useMoneyFormat } from "../../lib/privacy";
import { Link } from "@tanstack/react-router";
import { PageHeader } from "../../layout/page-header";
import { ApiError, apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Alert,
  Button,
  Card,
  DateInput,
  EmptyState,
  Icon,
  Select,
} from "@amuniva/ui";
import { useEffect, useId, useRef, useState } from "react";
import type { ReactNode } from "react";
import { formatDate, usdMinor } from "../../lib/format";
import { useI18n } from "../../lib/i18n";
import { useAccounts } from "../../lib/queries/accounts";
import { useIsHouseholdMember } from "../../lib/queries/spaces";
import { useTransactions } from "../../lib/queries/transactions";
import type { TransactionFilters } from "../../lib/queries/transactions";
import { FinanceDialog, PersonalSpace, QueryState } from "../finance";
import "../receivables/receivables.css";

import { EditMovement, movementDetailPath } from "./edit-movement";

type Movement = ApiSchemas["Movement"];
type MovementEffect =
  Movement["type"] | NonNullable<Movement["adjustment"]>["direction"];
const symbols = {
  INCOME: "income",
  EXPENSE: "expense",
  TRANSFER: "transfer",
  CARD_PAYMENT: "card",
  ADJUSTMENT: "wallet",
  LOAN_PAYMENT: "wallet",
  LOAN_DISBURSEMENT: "income",
  RECEIVABLE_COLLECTION: "income",
  REVERSAL: "reverse",
} as const;

export function ActivityPage({
  timeZone,
  initialFilters,
  initialMovementId,
}: {
  timeZone: string;
  initialFilters: TransactionFilters;
  initialMovementId?: string;
}) {
  const { t } = useI18n();
  return (
    <>
      <PageHeader>{t.activity}</PageHeader>
      <PersonalSpace>
        {(spaceId) => (
          <Card>
            <History
              spaceId={spaceId}
              timeZone={timeZone}
              filterable
              initialFilters={initialFilters}
              initialMovementId={initialMovementId}
            />
          </Card>
        )}
      </PersonalSpace>
    </>
  );
}

export function History({
  spaceId,
  timeZone,
  accountId,
  filterable = false,
  showAccountError = true,
  initialFilters = {},
  initialMovementId,
  limit,
  dateHeading = filterable ? "h2" : "h3",
}: {
  spaceId: string;
  timeZone: string;
  accountId?: string;
  filterable?: boolean;
  showAccountError?: boolean;
  initialFilters?: TransactionFilters;
  initialMovementId?: string;
  limit?: number;
  dateHeading?: "h2" | "h3" | "h4";
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const accounts = useAccounts(spaceId, "ALL");
  const categories = useQuery({
    queryKey: ["finance", spaceId, "activity-categories"],
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET("/api/v1/spaces/{spaceId}/categories", {
          signal,
          params: { path: { spaceId } },
        }),
      ),
    select: (data) => data.categories,
    retry: false,
  });
  const [filters, setFilters] = useState<TransactionFilters>(initialFilters);
  const [selected, setSelected] = useState(initialMovementId);
  const [success, setSuccess] = useState(false);
  const reversing = useSubmission();
  const reversalWait = useRetryWait();
  const editWait = useRetryWait();
  const rangeErrorId = useId();
  const DateHeading = dateHeading;
  const invalidRange = !!(
    filters.from &&
    filters.to &&
    filters.from > filters.to
  );
  const result = useTransactions(
    spaceId,
    { ...filters, accountId: accountId ?? filters.accountId, limit },
    !invalidRange,
  );
  const accountNames = new Map(
    accounts.data?.map(({ id, name }) => [id, name]),
  );
  const accountTypes = new Map(
    accounts.data?.map(({ id, type }) => [id, type]),
  );
  const categoryNames = new Map(
    categories.data?.map(({ id, name }) => [id, name]),
  );
  const movementLabel = (movement: Movement) => {
    if (movement.sharedExpense) {
      if (movement.type === "EXPENSE") return t.sharedExpense;
      if (movement.type === "ADJUSTMENT") return t.sharedRefund;
      if (movement.type === "REVERSAL" && movement.amount.startsWith("-"))
        return t.sharedRefundReversal;
    }
    if (movement.type === "RECEIVABLE_COLLECTION")
      return t.RECEIVABLE_COLLECTION;
    if (
      movement.type === "TRANSFER" &&
      movement.counterAccountId &&
      accountTypes.get(movement.counterAccountId) === "RECEIVABLE"
    )
      return t.receivableLendingLabel;
    return t[movement.type];
  };
  const summary = (movement: Movement) => {
    const primary = movement.accountId
      ? (accountNames.get(movement.accountId) ?? t.unknownAccount)
      : t.sharedExpense;
    if (!movement.counterAccountId) return primary;
    const counter =
      accountNames.get(movement.counterAccountId) ?? t.unknownAccount;
    // Reversals keep both account IDs. Loan disbursements and collections
    // originally flowed into the primary account. Other two-account writes
    // (including loan payments, which keep their breakdown) flowed out.
    if (movement.type === "REVERSAL") {
      const counterType = accountTypes.get(movement.counterAccountId);
      if (
        movement.receivableCollection ||
        (counterType && isLoanAccountType(counterType) && !movement.loanPayment)
      )
        return `${primary} → ${counter}`;
      if (!counterType && !movement.loanPayment)
        return `${primary} · ${counter}`;
      return `${counter} → ${primary}`;
    }
    const reversed =
      movement.type === "RECEIVABLE_COLLECTION" ||
      movement.type === "LOAN_DISBURSEMENT";
    return (reversed ? [counter, primary] : [primary, counter]).join(" → ");
  };
  const category = (movement: Movement) => {
    const categoryId =
      movement.categoryId ??
      movement.loanPayment?.categoryId ??
      movement.receivableCollection?.categoryId ??
      null;
    return categoryId
      ? (categoryNames.get(categoryId) ?? t.unknownCategory)
      : undefined;
  };
  const obligationPayment = (movement: Movement) =>
    movement.obligationPayment
      ? t.obligationPayment.replace(
          "{name}",
          movement.obligationPayment.obligationName,
        )
      : undefined;
  const effect = (movement: Movement): MovementEffect => {
    // Shared reversals carry the original signed consumption even if the
    // original is outside the loaded page. Display its opposite effect.
    if (movement.sharedExpense) {
      const refund = movement.amount.startsWith("-");
      return refund !== (movement.type === "REVERSAL") ? "INCOME" : "EXPENSE";
    }
    if (movement.adjustment) return movement.adjustment.direction;
    // Ordinary reversals carry no original type. Keep their magnitude
    // neutral even after loading another page or opening the original.
    if (movement.type === "REVERSAL" && movement.installmentPlan)
      return "INCOME";
    return movement.type;
  };
  const amount = (movement: Movement) => {
    const direction = effect(movement);
    const units = usdMinor(movement.amount.replace(/^-/, ""));
    return renderMoney(
      (direction === "EXPENSE" || direction === "DECREASE"
        ? -units
        : units
      ).toString(),
      locale,
      movement.currency,
      direction === "INCOME" || direction === "INCREASE",
    );
  };
  // effectiveDate is already a civil date. Only actual instants use the profile zone.
  const civilDate = (date: string) =>
    formatDate(new Date(date + "T00:00:00Z"), locale, "UTC");
  const groups = new Map<string, Movement[]>();
  for (const page of result.data?.pages ?? []) {
    for (const movement of page.transactions) {
      const group = groups.get(movement.effectiveDate) ?? [];
      group.push(movement);
      groups.set(movement.effectiveDate, group);
    }
  }
  function filter(key: keyof TransactionFilters, value: string) {
    setFilters((previous) => ({ ...previous, [key]: value || undefined }));
  }

  return (
    <>
      {filterable && (
        <search className="finance-filters" aria-label={t.activity}>
          {(
            [
              [
                "type",
                t.filterType,
                Object.keys(symbols).map((key) => ({
                  id: key,
                  name:
                    key === "ADJUSTMENT"
                      ? t.adjustmentFilter
                      : t[key as Movement["type"]],
                })),
              ],
              ["accountId", t.filterAccount, accounts.data ?? []],
              ["categoryId", t.filterCategory, categories.data ?? []],
            ] as const
          ).map(([key, label, options]) => (
            <label key={key}>
              {label}
              <Select
                data-active={!!filters[key]}
                value={filters[key] ?? ""}
                onChange={(event) => filter(key, event.target.value)}
              >
                <option value="">{t.all}</option>
                {options.map(({ id, name }) => (
                  <option value={id} key={id}>
                    {name}
                  </option>
                ))}
              </Select>
            </label>
          ))}
          <label>
            {t.from}
            <DateInput
              data-active={!!filters.from}
              aria-invalid={invalidRange || undefined}
              aria-describedby={invalidRange ? rangeErrorId : undefined}
              value={filters.from ?? ""}
              onChange={(event) => filter("from", event.target.value)}
            />
          </label>
          <label>
            {t.to}
            <DateInput
              data-active={!!filters.to}
              aria-invalid={invalidRange || undefined}
              aria-describedby={invalidRange ? rangeErrorId : undefined}
              value={filters.to ?? ""}
              onChange={(event) => filter("to", event.target.value)}
            />
          </label>
        </search>
      )}
      {showAccountError && accounts.isError && <QueryState query={accounts} />}
      {categories.isError && <QueryState query={categories} />}
      <Alert tone="success">{success ? t.reversedSuccess : undefined}</Alert>
      {invalidRange ? (
        <Alert>
          <span id={rangeErrorId}>{t.invalidRange}</span>
        </Alert>
      ) : (
        <>
          <QueryState query={result} layout="list" />
          <div aria-live="polite">
            {result.isSuccess && groups.size === 0 && (
              <EmptyState
                icon="activity"
                title={t.noMovements}
                description={t.activityEmptyHint}
                action={
                  <Link
                    className="ui-button ui-button--primary"
                    to="/app/movements/new"
                  >
                    {t.newMovement}
                  </Link>
                }
              />
            )}
          </div>
          {[...groups].map(([date, movements]) => (
            <section key={date}>
              <DateHeading className="finance-date">
                <time dateTime={date}>{civilDate(date)}</time>
              </DateHeading>
              <ul className="ui-list">
                {movements.map((movement) => (
                  <li key={movement.id}>
                    <button
                      type="button"
                      className="ui-row"
                      onClick={() => {
                        setSuccess(false);
                        setSelected(movement.id);
                      }}
                    >
                      <span className="finance-movement">
                        <span
                          className="finance-icon"
                          data-type={movement.type}
                          aria-hidden="true"
                        >
                          <Icon name={symbols[movement.type]} />
                        </span>
                        <span>
                          <strong>
                            {movementLabel(movement)}
                            {movement.reversedBy ? ` · ${t.reversed}` : ""}
                          </strong>
                          <small>
                            {[
                              obligationPayment(movement),
                              summary(movement),
                              category(movement),
                            ]
                              .filter(Boolean)
                              .join(" · ")}
                            {movement.installmentPlan && (
                              <>
                                {(obligationPayment(movement) ||
                                  summary(movement) ||
                                  category(movement)) &&
                                  " · "}
                                <span className="finance-badge">
                                  {t.installmentBadge
                                    .replace(
                                      "{paid}",
                                      String(
                                        movement.installmentPlan
                                          .paidInstallments,
                                      ),
                                    )
                                    .replace(
                                      "{count}",
                                      String(
                                        movement.installmentPlan.installments,
                                      ),
                                    )}
                                </span>
                              </>
                            )}
                          </small>
                        </span>
                      </span>
                      <strong
                        className={`finance-money finance-${effect(movement).toLowerCase()}`}
                      >
                        {amount(movement)}
                      </strong>
                    </button>
                  </li>
                ))}
              </ul>
            </section>
          ))}
          {!limit && result.hasNextPage && (
            <Button
              variant="secondary"
              busy={result.isFetchingNextPage}
              onClick={() => void result.fetchNextPage()}
            >
              {t.loadMore}
            </Button>
          )}
        </>
      )}
      {selected && (
        <FinanceDialog
          privateMovement
          title={t.movementDetail}
          focusKey={selected}
          closeDisabled={reversing.busy}
          onClose={() => setSelected(undefined)}
        >
          <div
            className="movement-detail"
            aria-live="polite"
            aria-atomic="true"
          >
            <MovementDetail
              key={selected}
              spaceId={spaceId}
              id={selected}
              timeZone={timeZone}
              summary={summary}
              category={category}
              label={movementLabel}
              obligationPayment={obligationPayment}
              categories={categories.data}
              isAccountActive={(id) =>
                accounts.data?.some(
                  (account) => account.id === id && account.status === "ACTIVE",
                ) ?? false
              }
              amount={amount}
              effect={effect}
              onSelect={setSelected}
              reversing={reversing}
              retryWait={reversalWait}
              editWait={editWait}
              onReversed={() => setSuccess(true)}
            />
          </div>
        </FinanceDialog>
      )}
    </>
  );
}

function MovementDetail({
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
  const { renderMoney, moneyText } = useMoneyFormat();
  const client = useQueryClient();
  const [editing, setEditing] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const confirmation = useRef<HTMLParagraphElement>(null);
  useEffect(() => {
    if (confirming) confirmation.current?.focus();
  }, [confirming]);
  const [reversed, setReversed] = useState(false);
  const detail = useQuery({
    queryKey: ["finance", spaceId, "transaction", id],
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET(movementDetailPath, {
          signal,
          params: { path: { spaceId, transactionId } },
        }),
      ),
    retry: false,
  });
  const reversal = useWriteMutation({
    mutationFn: () =>
      personalWrite(
        client,
        spaceId,
        `reversal:${id}`,
        { transactionId },
        async (key) =>
          unwrap(
            await apiClient.POST(
              "/api/v1/spaces/{spaceId}/transactions/{transactionId}/reversal",
              {
                params: {
                  path: { spaceId, transactionId },
                  header: {
                    "Idempotency-Key": key,
                  },
                },
              },
            ),
          ),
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
      <div>
        {movement && (
          <h3
            className={`finance-money finance-${effect(movement).toLowerCase()}`}
          >
            {label(movement)} · {amount(movement)}
          </h3>
        )}
      </div>
      <QueryState query={detail} layout="card" />
      {movement && (
        <>
          <p>
            {summary(movement)}
            {category(movement) ? ` · ${category(movement)}` : ""}
          </p>
          {movement.obligationPayment && <p>{obligationPayment(movement)}</p>}
          {movement.sharedExpense && <p>{t.sharedExpenseNote}</p>}
          {movement.sharedExpense &&
            sharedMember.isSuccess &&
            sharedMember.data && (
              <p>
                <Link
                  to="/app/household/expenses/$expenseId"
                  params={{ expenseId: movement.sharedExpense.expenseId }}
                >
                  {t.sharedExpenseFromMovement}
                </Link>
              </p>
            )}
          <p>
            <time dateTime={movement.createdAt}>
              {formatDate(new Date(movement.createdAt), locale, timeZone)}
            </time>
          </p>
          {movement.description && <p>{movement.description}</p>}
          {movement.installmentPlan && (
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
              onClick={() => onSelect(movement.reversalOf!)}
            >
              {t.reversalOf}
            </Button>
          )}
          {movement.reversedBy && (
            <Button
              variant="secondary"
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
            <Button variant="secondary" onClick={() => setEditing(true)}>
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
                  onClick={() => setConfirming(false)}
                >
                  {t.cancel}
                </Button>
              </div>
            ) : (
              <Button
                variant="secondary"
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
