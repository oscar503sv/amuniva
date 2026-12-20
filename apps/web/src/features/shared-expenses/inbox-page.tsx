import { useHouseholdSpace } from "../../lib/queries/spaces";
import { ReceivedPayments } from "../settlements/balances";
import { useSettlementIdentity } from "../settlements/queries";
import { apiClient, unwrap } from "@amuniva/api-client";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Alert, Button, Card, EmptyState } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { PageHeader } from "../../layout/page-header";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import {
  sharedExpenseKeys,
  StaleInboxCursor,
  useSharedExpenseInbox,
} from "../../lib/queries/shared-expenses";
import type { SharedExpenseInboxItem } from "../../lib/queries/shared-expenses";
import { QueryState } from "../finance";
import { formatCivilDate } from "../obligations/dates";
import { ExpenseActionDialog } from "./action-dialog";
import {
  invalidateSharedExpenses,
  sharedExpenseError,
  useIdempotentExpenseWrite,
} from "./commands";
import { actionLabel, dangerActions } from "./expense-actions";
import type { ExpenseAction } from "./expense-actions";
import "./shared-expenses.css";

const itemActions: Record<
  SharedExpenseInboxItem["action"],
  readonly ExpenseAction[]
> = {
  PAYER_RESPONSE: ["CONFIRM_PAYER", "REJECT_PAYER"],
  ALLOCATION_RESPONSE: ["ACCEPT", "REJECT"],
  ALLOCATION_VOID_CONFIRMATION: ["CONFIRM_VOID"],
  GIFT_CONFIRMATION: [],
  ADMIN_VOID_CONFIRMATION: [],
};

export function SharedExpenseInboxPage({
  timeZone,
}: { timeZone?: string } = {}) {
  const { t } = useI18n();
  const household = useHouseholdSpace();
  const query = useSharedExpenseInbox();
  const client = useQueryClient();
  const [refreshed, setRefreshed] = useState(false);
  const stale = query.error instanceof StaleInboxCursor;
  const items = query.data?.pages.flatMap((page) => page.items) ?? [];
  const [dialog, setDialog] = useState<{
    item: SharedExpenseInboxItem;
    action: ExpenseAction;
  }>();
  const page = useRef<HTMLDivElement>(null);
  const expenseList = useRef<HTMLUListElement>(null);
  const resolvedAt = useRef<number>(undefined);

  useEffect(() => {
    if (
      !stale ||
      !(
        client.getQueryState(sharedExpenseKeys.inbox)?.error instanceof
        StaleInboxCursor
      )
    )
      return;
    void client
      .resetQueries({ queryKey: sharedExpenseKeys.inbox, exact: true })
      .then(() => {
        if (
          !page.current ||
          client.getQueryState(sharedExpenseKeys.inbox)?.status !== "success"
        )
          return;
        setRefreshed(true);
        page.current.querySelector<HTMLElement>("h1")?.focus();
      });
  }, [client, stale]);

  // The resolved card leaves the list, taking the opener (and the focus)
  // with it. Once the list has refreshed, move focus to the card that took
  // its place, or to the heading when nothing is left.
  const settled = !dialog && !query.isFetching;
  useEffect(() => {
    if (resolvedAt.current === undefined || !settled) return;
    const cards = expenseList.current?.children;
    const target = cards?.length
      ? cards[Math.min(resolvedAt.current, cards.length - 1)]
      : undefined;
    resolvedAt.current = undefined;
    if (target instanceof HTMLElement && target.hasAttribute("tabindex"))
      target.focus();
    if (document.activeElement !== target)
      page.current?.querySelector<HTMLElement>("h1")?.focus();
  }, [settled, query.dataUpdatedAt]);

  const canShowDialog =
    dialog && household.data?.id === dialog.item.householdId;
  if (dialog && household.isSuccess && !canShowDialog) setDialog(undefined);

  const lastDialogHousehold = useRef<string>(undefined);
  useEffect(() => {
    if (dialog) {
      lastDialogHousehold.current = dialog.item.householdId;
      return;
    }
    const previous = lastDialogHousehold.current;
    lastDialogHousehold.current = undefined;
    if (previous && household.isSuccess && household.data?.id !== previous)
      page.current?.querySelector<HTMLElement>("h1")?.focus();
  }, [dialog, household.data?.id, household.isSuccess]);

  return (
    <div className="shared-page" ref={page}>
      <PageHeader actions={null}>
        {timeZone ? t.settlementInbox : t.sharedInbox}
      </PageHeader>
      {timeZone && <ReceivedPayments timeZone={timeZone} />}
      <p className="page-description">{t.sharedInboxIntro}</p>
      <div role="status">
        {refreshed && query.isSuccess ? t.settlementInboxRefreshed : ""}
      </div>
      <QueryState query={query} />
      {query.isSuccess &&
        (items.length === 0 ? (
          <EmptyState
            icon="check"
            title={t.sharedInboxEmpty}
            description={t.sharedInboxEmptyHint}
          />
        ) : (
          <ul className="shared-list" ref={expenseList}>
            {items.map((item) => (
              <li key={`${item.expenseId}/${item.action}`} tabIndex={-1}>
                <InboxCard
                  item={item}
                  onAction={(action) => setDialog({ item, action })}
                  onResolved={() => {
                    resolvedAt.current = items.indexOf(item);
                  }}
                />
              </li>
            ))}
          </ul>
        ))}
      {query.hasNextPage && (
        <Button
          variant="secondary"
          busy={query.isFetchingNextPage}
          onClick={() => void query.fetchNextPage()}
        >
          {t.sharedInboxMore}
        </Button>
      )}
      {canShowDialog && (
        <ExpenseActionDialog
          spaceId={dialog.item.householdId}
          expenseId={dialog.item.expenseId}
          action={dialog.action}
          onDone={() => {
            resolvedAt.current = Math.max(
              0,
              items.findIndex(
                ({ expenseId, action }) =>
                  expenseId === dialog.item.expenseId &&
                  action === dialog.item.action,
              ),
            );
          }}
          onClose={() => setDialog(undefined)}
        />
      )}
    </div>
  );
}

function InboxCard({
  item,
  onAction,
  onResolved,
}: {
  item: SharedExpenseInboxItem;
  onAction: (action: ExpenseAction) => void;
  onResolved: () => void;
}) {
  const { t, locale } = useI18n();
  const { moneyText, renderMoney } = useMoneyFormat();
  const share = item.allocationDeltaMinor ?? item.allocationMinor ?? "0";
  const total = item.deltaMinor ?? item.totalMinor ?? "0";
  if (
    item.action === "GIFT_CONFIRMATION" ||
    item.action === "ADMIN_VOID_CONFIRMATION"
  ) {
    const prompt =
      item.action === "GIFT_CONFIRMATION"
        ? t.settlementGiftInbox
            .replace("{amount}", moneyText(share, locale))
            .replace("{name}", () => item.displayName ?? t.balanceOther)
        : t.sharedInboxVoid.replace("{amount}", moneyText(share, locale));
    return (
      <InboxConfirmation item={item} prompt={prompt} onResolved={onResolved} />
    );
  }
  const prompt = {
    PAYER_RESPONSE: t.sharedInboxPayer.replace(
      "{total}",
      moneyText(total, locale),
    ),
    ALLOCATION_RESPONSE: (item.adjustmentOf
      ? t.settlementAdjustInbox
      : t.sharedInboxAllocation
    ).replace("{amount}", moneyText(share, locale)),
    ALLOCATION_VOID_CONFIRMATION: t.sharedInboxVoid.replace(
      "{amount}",
      moneyText(share, locale),
    ),
  }[item.action];
  return (
    <Card className="shared-card">
      <header className="shared-card__header">
        <h3>{item.description}</h3>
        <time className="shared-card__meta" dateTime={item.expenseDate}>
          {formatCivilDate(item.expenseDate, locale)}
        </time>
      </header>
      {item.adjustmentOf && (
        <span className="shared-card__meta">{t.settlementAdjustmentLabel}</span>
      )}
      <p className="shared-card__total">{renderMoney(total, locale)}</p>
      <p className="shared-card__meta">
        {item.action === "PAYER_RESPONSE"
          ? `${t.sharedRegisteredBy} · ${item.displayName ?? t.householdUnnamedMember}`
          : t.sharedExpensePaidBy.replace(
              "{name}",
              () => item.displayName ?? t.householdUnnamedMember,
            )}
      </p>
      <p className="shared-card__meta">{prompt}</p>
      <div className="shared-actions">
        {itemActions[item.action].map((action) => (
          <Button
            key={action}
            variant={dangerActions.has(action) ? "secondary" : "primary"}
            onClick={() => onAction(action)}
          >
            {t[actionLabel[action]]}
          </Button>
        ))}
        <Link
          to="/app/household/expenses/$expenseId"
          params={{ expenseId: item.expenseId }}
          className="ui-button ui-button--quiet"
        >
          <span className="ui-button__label">{t.sharedInboxOpen}</span>
        </Link>
      </div>
    </Card>
  );
}

function InboxConfirmation({
  item,
  prompt,
  onResolved,
}: {
  item: SharedExpenseInboxItem;
  prompt: string | undefined;
  onResolved: () => void;
}) {
  const { t, locale } = useI18n();
  const client = useQueryClient();
  const identity = useSettlementIdentity();
  const write = useIdempotentExpenseWrite(identity.data, item.householdId);
  const mutation = useMutation({
    mutationFn: () =>
      write(
        `inbox-confirm:${item.expenseId}:${item.action}`,
        { action: item.action },
        async (key) => {
          const path =
            item.action === "ADMIN_VOID_CONFIRMATION"
              ? "/api/v1/me/shared-expense-inbox/{householdId}/{expenseId}/confirm-void"
              : "/api/v1/me/shared-expense-inbox/{householdId}/{expenseId}/confirm-gift";
          await unwrap(
            await apiClient.POST(path, {
              params: {
                path: {
                  householdId: item.householdId,
                  expenseId: item.expenseId,
                },
                header: { "Idempotency-Key": key },
              },
            }),
          );
        },
      ),
    onSuccess: async () => {
      onResolved();
      await invalidateSharedExpenses(client, item.householdId);
    },
  });
  return (
    <Card className="shared-card">
      {item.action === "ADMIN_VOID_CONFIRMATION" && (
        <header className="shared-card__header">
          <h3>{item.description}</h3>
          {item.adjustmentOf && (
            <span className="shared-card__meta">
              {t.settlementAdjustmentLabel}
            </span>
          )}
          {item.occurredOn && (
            <time className="shared-card__meta" dateTime={item.occurredOn}>
              {formatCivilDate(item.occurredOn, locale)}
            </time>
          )}
        </header>
      )}
      {prompt && <p>{prompt}</p>}
      {mutation.error && (
        <Alert tone="error">{t[sharedExpenseError(mutation.error)]}</Alert>
      )}
      <QueryState query={identity} />
      <Button
        busy={mutation.isPending}
        disabled={!identity.data}
        onClick={() => mutation.mutate()}
      >
        {item.action === "GIFT_CONFIRMATION"
          ? t.settlementGiftConfirm
          : t.sharedConfirmVoid}
      </Button>
    </Card>
  );
}
