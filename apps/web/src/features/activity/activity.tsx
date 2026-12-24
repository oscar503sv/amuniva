import {
  useActivityCategories,
  useTransactions,
} from "../../lib/queries/transactions";
import { useSubmission } from "../../lib/use-write-mutation";
import { isLoanAccountType } from "../loans";
import { useMoneyFormat } from "../../lib/privacy";
import { Link } from "@tanstack/react-router";
import { PageChrome, PageHeader } from "../../layout/page-header";
import type { ApiSchemas } from "@amuniva/api-client";
import { useRetryWait } from "../../lib/retry-wait";
import {
  Alert,
  Button,
  Card,
  DateInput,
  EmptyState,
  Icon,
  Select,
  LoadingState,
} from "@amuniva/ui";
import { lazy, Suspense, use, useId, useRef, useState } from "react";
import { formatDate, usdMinor } from "../../lib/format";
import { useI18n } from "../../lib/i18n";
import { useAccounts } from "../../lib/queries/accounts";
import type { TransactionFilters } from "../../lib/queries/transactions";
import { FinanceDialog, PersonalSpace, QueryState } from "../finance";

import { AccountMark } from "../accounts";
import "./activity.css";

const MovementDetail = lazy(() => import("./movement-detail"));
export type Movement = ApiSchemas["Movement"];
export type MovementEffect =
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
          <Card className="activity-page">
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
  overview = false,
  initialFilters = {},
  initialMovementId,
  limit,
  dateHeading = filterable ? "h2" : "h3",
}: {
  spaceId: string;
  timeZone: string;
  accountId?: string;
  filterable?: boolean;
  overview?: boolean;
  initialFilters?: TransactionFilters;
  initialMovementId?: string;
  limit?: number;
  dateHeading?: "h2" | "h3" | "h4";
}) {
  const { t, locale } = useI18n();
  const { hidden, renderMoney } = useMoneyFormat();
  // The overview already owns this query, including its error and retry.
  const accounts = useAccounts(spaceId, "ALL", !overview);
  const categories = useActivityCategories(spaceId);
  const [filters, setFilters] = useState<TransactionFilters>(initialFilters);
  const [selected, setSelected] = useState(initialMovementId);
  const [success, setSuccess] = useState(false);
  const reversing = useSubmission();
  const reversalWait = useRetryWait();
  const editWait = useRetryWait();
  const mobile = use(PageChrome)?.mobile;
  const [expanded, setExpanded] = useState(!mobile);
  const filterId = useId();
  const filterToggle = useRef<HTMLButtonElement>(null);
  const filterCount = [
    filters.type,
    filters.accountId,
    filters.categoryId,
    filters.from,
    filters.to,
  ].filter(Boolean).length;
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
  const byId = new Map(accounts.data?.map((account) => [account.id, account]));
  function cardMark(movement: Movement) {
    for (const id of [movement.accountId, movement.counterAccountId]) {
      const account = id && byId.get(id);
      if (account && account.type === "CREDIT_CARD")
        return <AccountMark account={account} />;
    }
  }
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
      byId.get(movement.counterAccountId)?.type === "RECEIVABLE"
    )
      return t.receivableLendingLabel;
    return t[movement.type];
  };
  const summary = (movement: Movement) => {
    const primary = movement.accountId
      ? (byId.get(movement.accountId)?.name ?? t.unknownAccount)
      : t.sharedExpense;
    if (!movement.counterAccountId) return primary;
    const counter =
      byId.get(movement.counterAccountId)?.name ?? t.unknownAccount;
    // Reversals keep both account IDs. Loan disbursements and collections
    // originally flowed into the primary account. Other two-account writes
    // (including loan payments, which keep their breakdown) flowed out.
    if (movement.type === "REVERSAL") {
      const counterType = byId.get(movement.counterAccountId)?.type;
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
        <search className="activity-search" aria-label={t.activity}>
          <div className="activity-tools">
            <button
              type="button"
              ref={filterToggle}
              aria-controls={filterId}
              aria-expanded={expanded}
              onClick={() => setExpanded(!expanded)}
            >
              <Icon name="search" />
              {t.activityFilters}
              {filterCount > 0 && (
                <span className="finance-badge">{filterCount}</span>
              )}
              <Icon name="chevronDown" />
            </button>
            {filterCount > 0 && (
              <button
                type="button"
                onClick={() => {
                  setFilters({});
                  filterToggle.current?.focus();
                }}
              >
                <Icon name="close" />
                {t.activityReset}
              </button>
            )}
          </div>
          <div id={filterId} hidden={!expanded} className="finance-filters">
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
          </div>
        </search>
      )}
      {!overview && accounts.isError && <QueryState query={accounts} />}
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
            <section key={date} className="activity-day">
              <DateHeading className="finance-date">
                {filterable && <Icon name="calendar" />}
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
                          {filterable && !hidden && movement.description && (
                            <span className="activity-description">
                              {movement.description}
                            </span>
                          )}
                          <small>
                            {[
                              obligationPayment(movement),
                              summary(movement),
                              category(movement),
                            ]
                              .filter(Boolean)
                              .join(" · ")}
                            {!hidden && movement.installmentPlan && (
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
                      {filterable && cardMark(movement)}
                      <strong
                        className={`finance-money finance-${effect(movement).toLowerCase()}`}
                      >
                        {amount(movement)}
                      </strong>
                      {filterable && <Icon name="next" />}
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
            <Suspense
              fallback={<LoadingState layout="card" label={t.loading} />}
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
                    (account) =>
                      account.id === id && account.status === "ACTIVE",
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
            </Suspense>
          </div>
        </FinanceDialog>
      )}
    </>
  );
}
