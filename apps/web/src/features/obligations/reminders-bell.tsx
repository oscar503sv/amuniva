import { useWriteMutation } from "../../lib/use-write-mutation";
import { ApiError } from "@amuniva/api-client";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Alert, Button, EmptyState, Icon, LoadingState } from "@amuniva/ui";
import { type Ref, lazy, Suspense, useEffect, useRef, useState } from "react";
import { updateRemindersEnabled } from "../../lib/commands/profile";
import type { Profile } from "../../lib/api";
import { useMoneyFormat } from "../../lib/privacy";
import { chunkFailure } from "../../lib/lazy-page";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import { profileKey } from "../../lib/profile";
import { useAccounts } from "../../lib/queries/accounts";
import { useCategories } from "../../lib/queries/categories";
import type { ObligationOccurrence } from "../../lib/queries/obligations";
import {
  isReminderCursorError,
  reminderKeys,
  useReminders,
} from "../../lib/queries/reminders";
import type { Reminder } from "../../lib/queries/reminders";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { FinanceDialog } from "../finance";
import { moneyStringToMinor } from "../../lib/money";
import {
  dismissReminder,
  invalidateObligationFinance,
  obligationError,
  snoozeReminder,
} from "../../lib/commands/obligations";
import { CardInstallmentsDueNote } from "./card-installments-due";
import { ObligationQueryError } from "./query-error";
import "./reminders.css";

function relativeDueLabel(days: number, t: Record<Message, string>): string {
  if (days < -1) return t.remindersOverdueMany.replace("{n}", String(-days));
  if (days === -1) return t.remindersOverdueOne;
  if (days === 0) return t.remindersDueToday;
  if (days === 1) return t.remindersDueTomorrow;
  return t.remindersDueInDays.replace("{n}", String(days));
}

export function RemindersBell({
  spaceId,
  timeZone,
  remindersEnabled,
  triggerRef,
}: {
  triggerRef?: Ref<HTMLButtonElement>;
  spaceId: string | undefined;
  timeZone: string;
  remindersEnabled: boolean;
}) {
  const { t } = useI18n();
  if (!spaceId) {
    return (
      <Button
        className="reminders-bell"
        variant="quiet"
        icon="bell"
        aria-label={t.remindersTitle}
        disabled
      />
    );
  }
  return (
    <RemindersBellContent
      triggerRef={triggerRef}
      spaceId={spaceId}
      timeZone={timeZone}
      remindersEnabled={remindersEnabled}
    />
  );
}

function RemindersBellContent({
  spaceId,
  timeZone,
  remindersEnabled,
  triggerRef,
}: {
  triggerRef?: Ref<HTMLButtonElement>;
  spaceId: string;
  timeZone: string;
  remindersEnabled: boolean;
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const queryClient = useQueryClient();
  const retryWait = useRetryWait();
  const [open, setOpen] = useState(false);
  const [payReminder, setPayReminder] = useState<Reminder>();
  const [actionError, setActionError] = useState<Message>();
  const [announcement, setAnnouncement] = useState<Message>();
  const [loadedMore, setLoadedMore] = useState(0);
  const focusIndex = useRef<number | undefined>(undefined);
  const listRef = useRef<HTMLUListElement>(null);
  const remindersQuery = useReminders(spaceId, remindersEnabled, () => {
    setActionError("remindersCursorReset");
    setLoadedMore(0);
  });
  const reminders =
    remindersQuery.data?.pages.flatMap((page) => page.reminders ?? []) ?? [];
  const count = remindersQuery.data?.pages[0]?.count ?? reminders.length;
  useEffect(() => {
    const index = focusIndex.current;
    if (index === undefined) return;
    focusIndex.current = undefined;
    const items = listRef.current?.querySelectorAll<HTMLElement>(
      "[data-reminder-item]",
    );
    items?.[index]?.focus({ preventScroll: true });
  }, [reminders.length]);
  const action = useWriteMutation({
    mutationFn: async (input: {
      kind: "dismiss" | "snooze";
      occurrenceId: string;
    }) => {
      if (input.kind === "dismiss") {
        await dismissReminder(spaceId, input.occurrenceId);
      } else {
        await snoozeReminder(spaceId, input.occurrenceId, 1);
      }
    },
    retry: false,
  });
  const toggle = useWriteMutation({
    mutationFn: (next: boolean) => updateRemindersEnabled(next),
    retry: false,
  });

  const bellLabel = !remindersEnabled
    ? t.remindersBellDisabled
    : count === 0
      ? t.remindersBellEmptyLabel
      : t.remindersBellLabel.replace("{count}", String(count));

  async function runAction(kind: "dismiss" | "snooze", reminder: Reminder) {
    if (action.isPending || retryWait.blocked) return;
    retryWait.clear();
    setAnnouncement(undefined);
    setLoadedMore(0);
    setActionError(undefined);
    try {
      await action.mutateAsync({ kind, occurrenceId: reminder.occurrenceId });
      await invalidateObligationFinance(queryClient, spaceId);
      setAnnouncement(
        kind === "dismiss"
          ? "remindersDismissedSuccess"
          : "remindersSnoozedSuccess",
      );
    } catch (error) {
      retryWait.block(error);
      if (error instanceof ApiError && error.status === 401) return;
      if (
        error instanceof ApiError &&
        (error.status === 404 || error.status === 409)
      ) {
        await invalidateObligationFinance(queryClient, spaceId);
      }
      setActionError(obligationError(error));
    }
  }

  async function toggleReminders(next: boolean) {
    if (toggle.isPending || retryWait.blocked) return;
    retryWait.clear();
    setAnnouncement(undefined);
    setLoadedMore(0);
    setActionError(undefined);
    try {
      const profile = await toggle.mutateAsync(next);
      queryClient.setQueryData<Profile>(
        profileKey,
        (current) =>
          current && { ...current, remindersEnabled: profile.remindersEnabled },
      );
      if (next) {
        await queryClient.invalidateQueries({
          queryKey: reminderKeys.all(spaceId),
        });
      } else {
        queryClient.removeQueries({ queryKey: reminderKeys.all(spaceId) });
      }
      setAnnouncement(
        next ? "remindersEnabledSuccess" : "remindersDisabledSuccess",
      );
    } catch (error) {
      retryWait.block(error);
      if (error instanceof ApiError && error.status === 401) return;
      setActionError("remindersToggleError");
    }
  }

  function closeDialog() {
    setOpen(false);
    setLoadedMore(0);
    setAnnouncement(undefined);
  }

  async function loadMore() {
    if (remindersQuery.isFetchingNextPage || retryWait.blocked) return;
    retryWait.clear();
    setAnnouncement(undefined);
    setLoadedMore(0);
    setActionError(undefined);
    const previousCount = reminders.length;
    try {
      const result = await remindersQuery.fetchNextPage();
      if (result.isError) throw result.error;
      const added = result.data?.pages.at(-1)?.reminders.length ?? 0;
      if (added > 0) {
        setLoadedMore(added);
        focusIndex.current = previousCount;
      }
    } catch (error) {
      if (isReminderCursorError(error)) return;
      retryWait.block(error);
      if (error instanceof ApiError && error.status === 401) return;
      setActionError(obligationError(error));
      if (
        error instanceof ApiError &&
        (error.status === 404 || error.status === 409)
      ) {
        await invalidateObligationFinance(queryClient, spaceId);
      }
    }
  }

  return (
    <div className="reminders-bell-wrap">
      <button
        ref={triggerRef}
        type="button"
        className="ui-button ui-button--quiet reminders-bell"
        data-disabled={!remindersEnabled || undefined}
        aria-label={bellLabel}
        aria-haspopup="dialog"
        aria-expanded={open}
        onClick={() => {
          setActionError(undefined);
          setAnnouncement(undefined);
          setOpen(true);
        }}
      >
        <Icon name="bell" />
        {remindersEnabled && count > 0 && (
          <span
            key={count}
            className="reminders-bell__badge"
            aria-hidden="true"
          >
            {count > 99 ? "99+" : count}
          </span>
        )}
      </button>
      <span className="visually-hidden" role="status">
        {!open && announcement && t[announcement]}
      </span>
      {open && (
        <FinanceDialog
          title={t.remindersTitle}
          focusKey={t.remindersTitle}
          closeDisabled={toggle.isPending}
          onClose={closeDialog}
        >
          <span className="visually-hidden" role="status">
            {announcement
              ? t[announcement]
              : loadedMore > 0
                ? t.remindersLoadedMore.replace("{n}", String(loadedMore))
                : ""}
          </span>
          <div className="reminders-dialog">
            <Alert>
              {actionError && !retryWait.wait ? t[actionError] : undefined}
            </Alert>
            <RetryWait wait={retryWait.wait} />
            {!remindersEnabled ? (
              <p className="reminders-disabled">{t.remindersDisabledHint}</p>
            ) : remindersQuery.isPending ? (
              <LoadingState layout="list" label={t.remindersLoading} />
            ) : remindersQuery.isError && reminders.length === 0 ? (
              <ObligationQueryError
                error={remindersQuery.error}
                message="remindersLoadError"
                onRetry={() => void remindersQuery.refetch()}
              />
            ) : reminders.length === 0 ? (
              <EmptyState
                icon="bell"
                title={t.remindersEmpty}
                description={t.remindersEmptyHint}
              />
            ) : (
              <>
                <ul ref={listRef} className="ui-list reminders-list">
                  {reminders.map((reminder) => {
                    const name =
                      reminder.obligationName || t.paymentsUnknownObligation;
                    const disabled = action.isPending || retryWait.blocked;
                    const amount = renderMoney(
                      moneyStringToMinor(
                        reminder.expectedAmount,
                        reminder.currency,
                      ),
                      locale,
                      reminder.currency,
                    );
                    const pendingKind =
                      action.isPending &&
                      action.variables?.occurrenceId === reminder.occurrenceId
                        ? action.variables.kind
                        : undefined;
                    return (
                      <li
                        key={reminder.occurrenceId}
                        className="reminders-item"
                        data-reminder-item
                        data-overdue={reminder.overdue || undefined}
                        tabIndex={-1}
                      >
                        <div className="reminders-item__body">
                          <strong>{name}</strong>
                          <span className="reminders-item__due">
                            {relativeDueLabel(reminder.daysUntilDue, t)}
                          </span>
                          <strong className="finance-money">{amount}</strong>
                          <CardInstallmentsDueNote occurrence={reminder} />
                        </div>
                        <div className="reminders-item__actions">
                          <Button
                            variant="primary"
                            aria-label={`${t.paymentsPay} · ${name}`}
                            disabled={disabled}
                            onClick={() => {
                              closeDialog();
                              setPayReminder(reminder);
                            }}
                          >
                            {t.paymentsPay}
                          </Button>
                          {reminder.daysUntilDue > 0 && (
                            <Button
                              variant="secondary"
                              aria-label={`${t.remindersSnooze} · ${name}`}
                              busy={pendingKind === "snooze"}
                              disabled={disabled}
                              onClick={() => void runAction("snooze", reminder)}
                            >
                              {t.remindersSnooze}
                            </Button>
                          )}
                          <Button
                            variant="secondary"
                            aria-label={`${t.remindersDismiss} · ${name}`}
                            busy={pendingKind === "dismiss"}
                            disabled={disabled}
                            onClick={() => void runAction("dismiss", reminder)}
                          >
                            {t.remindersDismiss}
                          </Button>
                        </div>
                      </li>
                    );
                  })}
                </ul>
                {remindersQuery.hasNextPage && (
                  <Button
                    variant="secondary"
                    busy={remindersQuery.isFetchingNextPage}
                    disabled={action.isPending || retryWait.blocked}
                    onClick={() => void loadMore()}
                  >
                    {t.remindersLoadMore}
                  </Button>
                )}
              </>
            )}
            <div className="reminders-footer">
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
                onClick={closeDialog}
              >
                {t.paymentsViewAll}
              </Link>
              <Button
                variant="quiet"
                busy={toggle.isPending}
                disabled={retryWait.blocked}
                onClick={() => void toggleReminders(!remindersEnabled)}
              >
                {remindersEnabled
                  ? t.remindersGlobalToggleOff
                  : t.remindersGlobalToggleOn}
              </Button>
            </div>
          </div>
        </FinanceDialog>
      )}
      {payReminder && (
        <ReminderPayDialog
          spaceId={spaceId}
          reminder={payReminder}
          timeZone={timeZone}
          onClose={() => setPayReminder(undefined)}
          onDone={(message) => {
            setPayReminder(undefined);
            setAnnouncement(message);
          }}
        />
      )}
    </div>
  );
}

const PayOccurrenceDialog = lazy(async () => ({
  default: (await import("./occurrence-dialogs").catch(chunkFailure))
    .PayOccurrenceDialog,
}));

function ReminderPayDialog({
  spaceId,
  reminder,
  timeZone,
  onClose,
  onDone,
}: {
  spaceId: string;
  reminder: Reminder;
  timeZone: string;
  onClose: () => void;
  onDone: (message: Message) => void;
}) {
  const { t } = useI18n();
  const accountsQuery = useAccounts(spaceId, "ALL");
  const categoriesQuery = useCategories(spaceId, "EXPENSE");
  const title = t.paymentsPayTitle.replace(
    "{name}",
    reminder.obligationName || t.paymentsUnknownObligation,
  );
  const failed = accountsQuery.isError
    ? accountsQuery
    : categoriesQuery.isError
      ? categoriesQuery
      : undefined;
  if (accountsQuery.isPending || categoriesQuery.isPending) {
    return (
      <FinanceDialog title={title} focusKey={title} onClose={onClose}>
        <LoadingState label={t.loading} />
      </FinanceDialog>
    );
  }
  if (failed) {
    return (
      <FinanceDialog title={title} focusKey={title} onClose={onClose}>
        <ObligationQueryError
          error={failed.error}
          message="obligationsLoadError"
          onRetry={() => {
            if (accountsQuery.isError) void accountsQuery.refetch();
            if (categoriesQuery.isError) void categoriesQuery.refetch();
          }}
        />
      </FinanceDialog>
    );
  }
  const accounts = (accountsQuery.data ?? []).filter(
    (account) =>
      account.status === "ACTIVE" &&
      (account.class === "ASSET" || account.class === "LIABILITY"),
  );
  const categories = (categoriesQuery.data ?? []).filter(
    (category) => category.kind === "EXPENSE" && category.active,
  );
  const occurrence: ObligationOccurrence = {
    id: reminder.occurrenceId,
    obligationId: reminder.obligationId,
    dueDate: reminder.dueDate,
    expectedAmount: reminder.expectedAmount,
    currency: reminder.currency,
    status: "PENDING",
    transactionId: null,
    paidAmount: null,
    paidAt: null,
    // The payment dialog resolves the current destination by obligation ID.
    cardAccountId: null,
    loanAccountId: null,
    cardInstallmentsDue: reminder.cardInstallmentsDue,
  };
  return (
    <Suspense fallback={<LoadingState label={t.loading} />}>
      <PayOccurrenceDialog
        spaceId={spaceId}
        occurrence={occurrence}
        accounts={accounts}
        identityAccounts={accountsQuery.data}
        categories={categories}
        timeZone={timeZone}
        onClose={onClose}
        onDone={onDone}
      />
    </Suspense>
  );
}
