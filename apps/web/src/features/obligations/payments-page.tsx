import { PageHeader } from "../../layout/page-header";
import { ApiError } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
  Alert,
  Button,
  Card,
  DateInput,
  EmptyState,
  Icon,
  LoadingState,
  SegmentedControl,
  Select,
  Skeleton,
} from "@amuniva/ui";
import { useState } from "react";
import type { ReactNode } from "react";
import { useMoneyFormat } from "../../lib/privacy";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import { useAccounts } from "../../lib/queries/accounts";
import { useCategories } from "../../lib/queries/categories";
import type { Category } from "../../lib/queries/categories";
import {
  useObligations,
  useOccurrenceSummary,
  useOccurrences,
} from "../../lib/queries/obligations";
import { useReminders } from "../../lib/queries/reminders";
import type {
  ObligationOccurrence,
  OccurrenceStatus,
} from "../../lib/queries/obligations";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { PersonalSpace, QueryState } from "../finance";
import { isLoanAccountType } from "../loans/form";
import { isReceivableAccountType } from "../receivables/form";
import { moneyStringToMinor } from "../movement-form/amount";
import { todayInTimeZone } from "../movement-form/date";
import {
  invalidateObligationFinance,
  obligationError,
  skipOccurrence,
  unskipOccurrence,
} from "./commands";
import {
  addDays,
  formatCivilDate,
  groupOccurrences,
  monthBounds,
  validOccurrenceRange,
} from "./dates";
import type { RecurrenceGroupKey } from "./dates";
import { CardInstallmentsDueNote } from "./card-installments-due";
import { ObligationsView } from "./obligations-view";
import {
  AdjustOccurrenceDialog,
  LinkOccurrenceDialog,
  PayOccurrenceDialog,
  UnlinkOccurrenceDialog,
} from "./occurrence-dialogs";
import { ObligationQueryError } from "./query-error";
import "./obligations.css";

type Account = ApiSchemas["Account"];

export type PaymentsTab = "upcoming" | "obligations";

export type PaymentsFilters = {
  status?: OccurrenceStatus;
  from?: string;
  to?: string;
  showClosed: boolean;
};

const GROUP_MESSAGES: Record<RecurrenceGroupKey, Message> = {
  overdue: "paymentsGroupOverdue",
  today: "paymentsGroupToday",
  week: "paymentsGroupWeek",
  month: "paymentsGroupMonth",
  past: "paymentsGroupPast",
  later: "paymentsGroupLater",
};

const STATUS_MESSAGES = {
  PENDING: "paymentsStatusPending",
  PAID: "paymentsStatusPaid",
  SKIPPED: "paymentsStatusSkipped",
  OVERDUE: "paymentsOverdue",
} as const;

type DisplayStatus = keyof typeof STATUS_MESSAGES;

const STATUS_ICONS = {
  PENDING: "clock",
  PAID: "check",
  SKIPPED: "skip",
  OVERDUE: "alert",
} as const;

export function PaymentsPage({
  timeZone,
  tab,
  filters,
  onTabChange,
  onFiltersChange,
}: {
  timeZone: string;
  tab: PaymentsTab;
  filters: PaymentsFilters;
  onTabChange: (tab: PaymentsTab) => void;
  onFiltersChange: (filters: PaymentsFilters) => void;
}) {
  const { t } = useI18n();
  return (
    <div className="payments-page">
      <PageHeader>{t.payments}</PageHeader>
      <p className="page-description">{t.paymentsIntro}</p>
      <PersonalSpace>
        {(spaceId, currency) => (
          <PaymentsContent
            key={spaceId}
            spaceId={spaceId}
            currency={currency}
            timeZone={timeZone}
            tab={tab}
            filters={filters}
            onTabChange={onTabChange}
            onFiltersChange={onFiltersChange}
          />
        )}
      </PersonalSpace>
    </div>
  );
}

function PaymentsContent({
  spaceId,
  currency,
  timeZone,
  tab,
  filters,
  onTabChange,
  onFiltersChange,
}: {
  spaceId: string;
  currency: string;
  timeZone: string;
  tab: PaymentsTab;
  filters: PaymentsFilters;
  onTabChange: (tab: PaymentsTab) => void;
  onFiltersChange: (filters: PaymentsFilters) => void;
}) {
  const { t } = useI18n();
  const [creating, setCreating] = useState(false);
  const [announcement, setAnnouncement] = useState<Message>();
  const obligationsQuery = useObligations(spaceId);
  const accountsQuery = useAccounts(spaceId, "ALL");
  const categoriesQuery = useCategories(spaceId, "EXPENSE");
  const accounts = accountsQuery.data ?? [];
  const categories = categoriesQuery.data ?? [];

  if (accountsQuery.isPending || categoriesQuery.isPending) {
    return (
      <div className="payments-section">
        <LoadingState label={t.paymentsLoading} />
      </div>
    );
  }

  return (
    <>
      <div className="payments-tabs">
        <SegmentedControl
          label={t.paymentsTabsLabel}
          value={tab}
          options={[
            { value: "upcoming", label: t.paymentsUpcomingTab },
            { value: "obligations", label: t.paymentsObligationsTab },
          ]}
          onChange={(next) => {
            setAnnouncement(undefined);
            onTabChange(next);
          }}
        />
      </div>
      <Alert tone="success">{announcement ? t[announcement] : undefined}</Alert>
      {(accountsQuery.isError || categoriesQuery.isError) && (
        <ObligationQueryError
          error={
            accountsQuery.isError ? accountsQuery.error : categoriesQuery.error
          }
          message="paymentsSupportingError"
          onRetry={() => {
            if (accountsQuery.isError) void accountsQuery.refetch();
            if (categoriesQuery.isError) void categoriesQuery.refetch();
          }}
        />
      )}
      {tab === "upcoming" ? (
        <UpcomingPaymentsView
          spaceId={spaceId}
          currency={currency}
          timeZone={timeZone}
          filters={filters}
          onFiltersChange={onFiltersChange}
          obligationsQuery={obligationsQuery}
          accounts={accounts}
          categories={categories}
          onAnnounce={setAnnouncement}
          onCreateFirst={() => {
            onTabChange("obligations");
            setCreating(true);
          }}
        />
      ) : (
        <ObligationsView
          spaceId={spaceId}
          currency={currency}
          timeZone={timeZone}
          accounts={accounts}
          categories={categories}
          query={obligationsQuery}
          creating={creating}
          onCreatingChange={setCreating}
          onAnnounce={setAnnouncement}
        />
      )}
    </>
  );
}

type ObligationsQuery = ReturnType<typeof useObligations>;

function UpcomingPaymentsView({
  spaceId,
  currency,
  timeZone,
  filters,
  onFiltersChange,
  obligationsQuery,
  accounts,
  categories,
  onAnnounce,
  onCreateFirst,
}: {
  spaceId: string;
  currency: string;
  timeZone: string;
  filters: PaymentsFilters;
  onFiltersChange: (filters: PaymentsFilters) => void;
  obligationsQuery: ObligationsQuery;
  accounts: Account[];
  categories: Category[];
  onAnnounce: (message: Message) => void;
  onCreateFirst: () => void;
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const queryClient = useQueryClient();
  const retryWait = useRetryWait();
  const [skipFailure, setSkipFailure] = useState<Message>();
  const [dialog, setDialog] = useState<{
    kind: "pay" | "link" | "adjust" | "unlink";
    occurrence: ObligationOccurrence;
  }>();
  const today = todayInTimeZone(timeZone);
  const month = monthBounds(today);
  const defaultFrom = addDays(today, -275);
  const defaultTo = addDays(today, 90);
  const from = filters.from ?? defaultFrom;
  const to = filters.to ?? defaultTo;
  const rangeValid = validOccurrenceRange(from, to);
  const effectiveStatus =
    filters.status ?? (filters.showClosed ? undefined : "PENDING");
  const occurrencesQuery = useOccurrences(
    spaceId,
    { from, to, status: effectiveStatus },
    rangeValid,
  );
  const summaryQuery = useOccurrenceSummary(spaceId, {
    monthFrom: month.from,
    monthTo: month.to,
    overdueFrom: addDays(today, -365),
    overdueTo: addDays(today, -1),
  });
  const skipMutation = useMutation({
    mutationFn: async (input: {
      kind: "skip" | "unskip";
      occurrenceId: string;
    }) =>
      input.kind === "skip"
        ? skipOccurrence(spaceId, input.occurrenceId)
        : unskipOccurrence(spaceId, input.occurrenceId),
    retry: false,
  });

  const obligations =
    obligationsQuery.data?.pages.flatMap((page) => page.obligations) ?? [];
  const obligationMap = new Map(
    obligations.map((obligation) => [obligation.id, obligation]),
  );
  const accountNames = new Map(
    accounts.map((account) => [account.id, account.name]),
  );
  const occurrences =
    occurrencesQuery.data?.pages.flatMap((page) => page.occurrences) ?? [];
  const groups = groupOccurrences(occurrences, today);
  const linkedIds = occurrences
    .map((occurrence) => occurrence.transactionId)
    .filter((id): id is string => Boolean(id));
  const noObligations = obligationsQuery.isSuccess && obligations.length === 0;
  const loading = occurrencesQuery.isPending || obligationsQuery.isPending;
  const failedQuery = occurrencesQuery.isError
    ? { error: occurrencesQuery.error, refetch: occurrencesQuery.refetch }
    : obligationsQuery.isError
      ? { error: obligationsQuery.error, refetch: obligationsQuery.refetch }
      : undefined;
  const hasActiveFilters = Boolean(
    filters.status || filters.from || filters.to || filters.showClosed,
  );

  const activeAccounts = accounts.filter(
    (account) =>
      account.status === "ACTIVE" &&
      (account.class === "ASSET" || account.class === "LIABILITY") &&
      !isLoanAccountType(account.type) &&
      !isReceivableAccountType(account.type),
  );
  const activeCategories = categories.filter(
    (category) => category.kind === "EXPENSE" && category.active,
  );

  async function runSkip(
    occurrence: ObligationOccurrence,
    kind: "skip" | "unskip",
  ) {
    if (skipMutation.isPending || retryWait.blocked) return;
    retryWait.clear();
    setSkipFailure(undefined);
    try {
      await skipMutation.mutateAsync({ kind, occurrenceId: occurrence.id });
      await invalidateObligationFinance(queryClient, spaceId);
      onAnnounce(
        kind === "skip" ? "paymentsSkippedSuccess" : "paymentsUnskippedSuccess",
      );
    } catch (error) {
      retryWait.block(error);
      setSkipFailure(obligationError(error));
      if (
        error instanceof ApiError &&
        error.status === 409 &&
        error.code === "OBLIGATION_STATE_CONFLICT"
      ) {
        void invalidateObligationFinance(queryClient, spaceId);
      }
    }
  }

  function setStatus(value: string) {
    const status = value === "" ? undefined : (value as OccurrenceStatus);
    onFiltersChange({
      ...filters,
      status,
      showClosed:
        status === "PAID" || status === "SKIPPED" ? true : filters.showClosed,
    });
  }

  function setShowClosed(checked: boolean) {
    if (
      !checked &&
      (filters.status === "PAID" || filters.status === "SKIPPED")
    ) {
      onFiltersChange({ ...filters, showClosed: false, status: undefined });
    } else {
      onFiltersChange({ ...filters, showClosed: checked });
    }
  }

  function clearFilters() {
    onFiltersChange({
      status: undefined,
      from: undefined,
      to: undefined,
      showClosed: false,
    });
  }

  function closeDialog() {
    setDialog(undefined);
  }

  function dialogOccurrenceName(occurrence: ObligationOccurrence) {
    return (
      obligationMap.get(occurrence.obligationId)?.name ??
      t.paymentsUnknownObligation
    );
  }

  function statusFor(occurrence: ObligationOccurrence): DisplayStatus {
    if (occurrence.status === "PENDING" && occurrence.dueDate < today)
      return "OVERDUE";
    return occurrence.status;
  }

  function renderRow(occurrence: ObligationOccurrence) {
    const obligation = obligationMap.get(occurrence.obligationId);
    const name = obligation?.name ?? t.paymentsUnknownObligation;
    const displayStatus = statusFor(occurrence);
    const status = displayStatus === "OVERDUE" ? "PENDING" : displayStatus;
    const expected = renderMoney(
      moneyStringToMinor(occurrence.expectedAmount, occurrence.currency),
      locale,
      occurrence.currency,
    );
    const paid =
      occurrence.paidAmount !== null
        ? renderMoney(
            moneyStringToMinor(occurrence.paidAmount, occurrence.currency),
            locale,
            occurrence.currency,
          )
        : undefined;
    const suggestedAccount =
      obligation?.suggestedAccountId !== null &&
      obligation?.suggestedAccountId !== undefined
        ? accountNames.get(obligation.suggestedAccountId)
        : undefined;
    const actionDisabled =
      skipMutation.isPending || retryWait.blocked || dialog !== undefined;
    const actionLabel = (action: string) => `${action} · ${name}`;
    return (
      <li
        key={occurrence.id}
        className="payments-row"
        data-status={displayStatus}
      >
        <div className="payments-row__body">
          <div className="payments-row__title">
            <strong>{name}</strong>
            <span className="payments-badge" data-status={displayStatus}>
              <Icon name={STATUS_ICONS[displayStatus]} />
              {t[STATUS_MESSAGES[displayStatus]]}
            </span>
          </div>
          <div className="payments-row__meta">
            <span className="payments-row__date">
              <Icon name="calendar" />
              <time dateTime={occurrence.dueDate}>
                {formatCivilDate(occurrence.dueDate, locale)}
              </time>
            </span>
            <strong className="finance-money">{expected}</strong>
            {occurrence.status === "PAID" &&
              paid &&
              occurrence.paidAmount !== occurrence.expectedAmount && (
                <small>
                  {t.paymentsPaidAmount} {paid}
                </small>
              )}
            {suggestedAccount && (
              <small>
                {t.paymentsSuggestedAccount.replace(
                  "{account}",
                  suggestedAccount,
                )}
              </small>
            )}
          </div>
          <CardInstallmentsDueNote occurrence={occurrence} />
        </div>
        <div className="payments-row__actions">
          {status === "PENDING" && (
            <>
              <Button
                variant="primary"
                aria-label={actionLabel(t.paymentsPay)}
                disabled={actionDisabled}
                onClick={() => setDialog({ kind: "pay", occurrence })}
              >
                {t.paymentsPay}
              </Button>
              <Button
                variant="secondary"
                aria-label={actionLabel(t.paymentsLink)}
                disabled={actionDisabled}
                onClick={() => setDialog({ kind: "link", occurrence })}
              >
                {t.paymentsLink}
              </Button>
              <Button
                variant="secondary"
                aria-label={actionLabel(t.paymentsAdjust)}
                disabled={actionDisabled}
                onClick={() => setDialog({ kind: "adjust", occurrence })}
              >
                {t.paymentsAdjust}
              </Button>
              <Button
                variant="quiet"
                aria-label={actionLabel(t.paymentsSkip)}
                disabled={actionDisabled}
                onClick={() => void runSkip(occurrence, "skip")}
              >
                {t.paymentsSkip}
              </Button>
            </>
          )}
          {status === "PAID" && (
            <>
              {occurrence.transactionId && (
                <Link
                  className="ui-button ui-button--secondary"
                  to="/app/activity"
                  search={{
                    categoryId: undefined,
                    from: undefined,
                    to: undefined,
                  }}
                  aria-label={actionLabel(t.paymentsViewMovement)}
                >
                  <span className="ui-button__label">
                    <Icon name="activity" />
                    {t.paymentsViewMovement}
                  </span>
                </Link>
              )}
              <Button
                variant="secondary"
                aria-label={actionLabel(t.paymentsUnlink)}
                disabled={actionDisabled}
                onClick={() => setDialog({ kind: "unlink", occurrence })}
              >
                {t.paymentsUnlink}
              </Button>
            </>
          )}
          {status === "SKIPPED" && (
            <Button
              variant="secondary"
              aria-label={actionLabel(t.paymentsUnskip)}
              disabled={actionDisabled}
              onClick={() => void runSkip(occurrence, "unskip")}
            >
              {t.paymentsUnskip}
            </Button>
          )}
        </div>
      </li>
    );
  }

  return (
    <section className="payments-section" aria-labelledby="upcoming-heading">
      <h2 id="upcoming-heading" className="visually-hidden">
        {t.paymentsUpcomingTab}
      </h2>
      <PaymentsSummary query={summaryQuery} currency={currency} />
      <search
        className="finance-filters payments-filters"
        aria-label={t.paymentsFilters}
      >
        <label>
          {t.paymentsStatusFilter}
          <Select
            value={filters.status ?? ""}
            onChange={(event) => setStatus(event.target.value)}
          >
            <option value="">{t.paymentsStatusAll}</option>
            <option value="PENDING">{t.paymentsStatusPending}</option>
            <option value="PAID">{t.paymentsStatusPaid}</option>
            <option value="SKIPPED">{t.paymentsStatusSkipped}</option>
          </Select>
        </label>
        <label className="finance-checkbox payments-show-closed">
          <input
            type="checkbox"
            checked={filters.showClosed}
            onChange={(event) => setShowClosed(event.target.checked)}
          />
          {t.paymentsShowClosed}
        </label>
        <label>
          {t.paymentsFrom}
          <DateInput
            value={from}
            onChange={(event) =>
              onFiltersChange({
                ...filters,
                from: event.target.value || undefined,
              })
            }
          />
        </label>
        <label>
          {t.paymentsTo}
          <DateInput
            value={to}
            onChange={(event) =>
              onFiltersChange({
                ...filters,
                to: event.target.value || undefined,
              })
            }
          />
        </label>
        {hasActiveFilters && (
          <Button variant="quiet" onClick={clearFilters}>
            {t.paymentsClearFilters}
          </Button>
        )}
      </search>
      {!rangeValid ? (
        <Alert>{t.paymentsInvalidRange}</Alert>
      ) : loading ? (
        <LoadingState label={t.paymentsLoading} />
      ) : failedQuery ? (
        <ObligationQueryError
          error={failedQuery.error}
          message="paymentsLoadError"
          onRetry={() => {
            if (occurrencesQuery.isError) void occurrencesQuery.refetch();
            if (obligationsQuery.isError) void obligationsQuery.refetch();
          }}
        />
      ) : noObligations ? (
        <Card>
          <EmptyState icon="payments">
            <h3>{t.paymentsEmpty}</h3>
            <p>{t.paymentsEmptyHint}</p>
            <Button icon="plus" onClick={onCreateFirst}>
              {t.paymentsCreateFirst}
            </Button>
          </EmptyState>
        </Card>
      ) : (
        <>
          <Alert>
            {skipFailure && !retryWait.wait ? t[skipFailure] : undefined}
          </Alert>
          <RetryWait wait={retryWait.wait} />
          {occurrences.length === 0 ? (
            <EmptyState icon="calendar">
              <p>{t.paymentsNoResults}</p>
              {hasActiveFilters && (
                <Button variant="secondary" onClick={clearFilters}>
                  {t.paymentsClearFilters}
                </Button>
              )}
            </EmptyState>
          ) : (
            groups.map((group) => (
              <section key={group.key} className="payments-group">
                <h3 className="payments-group-heading">
                  {t[GROUP_MESSAGES[group.key]]}
                </h3>
                <ul className="ui-list payments-list">
                  {group.occurrences.map(renderRow)}
                </ul>
              </section>
            ))
          )}
          {occurrencesQuery.hasNextPage && (
            <div className="payments-load-more">
              <Button
                variant="secondary"
                busy={occurrencesQuery.isFetchingNextPage}
                onClick={() => void occurrencesQuery.fetchNextPage()}
              >
                {t.paymentsLoadMore}
              </Button>
            </div>
          )}
        </>
      )}
      {dialog?.kind === "pay" && (
        <PayOccurrenceDialog
          spaceId={spaceId}
          occurrence={dialog.occurrence}
          obligation={obligationMap.get(dialog.occurrence.obligationId)}
          accounts={activeAccounts}
          categories={activeCategories}
          timeZone={timeZone}
          onClose={closeDialog}
          onDone={(message) => {
            closeDialog();
            onAnnounce(message);
          }}
        />
      )}
      {dialog?.kind === "link" && (
        <LinkOccurrenceDialog
          spaceId={spaceId}
          occurrence={dialog.occurrence}
          obligationName={dialogOccurrenceName(dialog.occurrence)}
          accounts={accounts}
          categories={categories}
          knownLinkedIds={linkedIds}
          today={today}
          onClose={closeDialog}
          onDone={(message) => {
            closeDialog();
            onAnnounce(message);
          }}
        />
      )}
      {dialog?.kind === "adjust" && (
        <AdjustOccurrenceDialog
          spaceId={spaceId}
          occurrence={dialog.occurrence}
          onClose={closeDialog}
          onDone={(message) => {
            closeDialog();
            onAnnounce(message);
          }}
        />
      )}
      {dialog?.kind === "unlink" && (
        <UnlinkOccurrenceDialog
          spaceId={spaceId}
          occurrence={dialog.occurrence}
          obligationName={dialogOccurrenceName(dialog.occurrence)}
          onClose={closeDialog}
          onDone={(message) => {
            closeDialog();
            onAnnounce(message);
          }}
        />
      )}
    </section>
  );
}

function PaymentsSummary({
  query,
  currency,
}: {
  query: ReturnType<typeof useOccurrenceSummary>;
  currency: string;
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  if (query.isPending) {
    return (
      <section className="payments-summary" aria-label={t.paymentsSummaryLabel}>
        <p role="status" className="visually-hidden">
          {t.paymentsSummaryLoading}
        </p>
        <Skeleton />
        <Skeleton />
      </section>
    );
  }
  if (query.isError) {
    return (
      <ObligationQueryError
        error={query.error}
        message="paymentsSummaryError"
        onRetry={() => void query.refetch()}
      />
    );
  }
  return (
    <section className="payments-summary" aria-label={t.paymentsSummaryLabel}>
      <dl>
        <div>
          <dt>{t.paymentsSummaryMonth}</dt>
          <dd className="finance-money">
            {renderMoney(query.data.monthPendingMinor, locale, currency)}
          </dd>
        </div>
        <div>
          <dt>{t.paymentsSummaryOverdue}</dt>
          <dd className="finance-money">{query.data.overdueCount}</dd>
        </div>
      </dl>
    </section>
  );
}

export function UpcomingPaymentsOverview({
  spaceId,
  timeZone,
  currency,
  remindersEnabled,
}: {
  spaceId: string;
  timeZone: string;
  currency: string;
  remindersEnabled: boolean;
}): ReactNode {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const today = todayInTimeZone(timeZone);
  const occurrences = useOccurrences(spaceId, {
    from: today,
    to: addDays(today, 90),
    status: "PENDING",
  });
  const obligations = useObligations(spaceId);
  const reminders = useReminders(spaceId, remindersEnabled);
  const items = (
    occurrences.data?.pages.flatMap((page) => page.occurrences) ?? []
  ).slice(0, 3);
  const names = new Map(
    (obligations.data?.pages.flatMap((page) => page.obligations) ?? []).map(
      (obligation) => [obligation.id, obligation.name],
    ),
  );
  const reminderIds = new Set(
    (reminders.data?.pages ?? []).flatMap((page) =>
      page.reminders.map((reminder) => reminder.occurrenceId),
    ),
  );
  return (
    <section className="payments-overview">
      <h3>{t.paymentsUpcomingTab}</h3>
      <QueryState query={occurrences} />
      {occurrences.isSuccess && items.length > 0 && (
        <QueryState query={obligations} />
      )}
      {occurrences.isSuccess && items.length === 0 && (
        <EmptyState icon="calendar" title={t.paymentsOverviewEmpty} />
      )}
      {remindersEnabled && reminders.isError && (
        <QueryState query={reminders} />
      )}
      {occurrences.isSuccess && !obligations.isPending && items.length > 0 && (
        <ul className="ui-list">
          {items.map((occurrence) => (
            <li key={occurrence.id} className="payments-overview__item">
              <span>
                <strong>
                  {names.get(occurrence.obligationId) ??
                    t.paymentsUnknownObligation}
                </strong>
                {reminderIds.has(occurrence.id) && (
                  <span className="reminders-active-tag">
                    <Icon name="bell" />
                    {t.remindersActive}
                  </span>
                )}
                <small>
                  <time dateTime={occurrence.dueDate}>
                    {formatCivilDate(occurrence.dueDate, locale)}
                  </time>
                  {" · "}
                  {t[STATUS_MESSAGES[occurrence.status]]}
                </small>
              </span>
              <strong className="finance-money">
                {renderMoney(
                  moneyStringToMinor(
                    occurrence.expectedAmount,
                    occurrence.currency,
                  ),
                  locale,
                  occurrence.currency ?? currency,
                )}
              </strong>
            </li>
          ))}
        </ul>
      )}
      <Link
        className="budget-link"
        to="/app/payments"
        search={{
          tab: undefined,
          status: undefined,
          showClosed: undefined,
          from: undefined,
          to: undefined,
        }}
      >
        {t.paymentsViewAll}
        <Icon name="arrow" />
      </Link>
    </section>
  );
}
