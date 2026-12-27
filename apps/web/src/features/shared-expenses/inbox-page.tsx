import {
  confirmInboxItem,
  invalidateSharedExpenses,
  sharedExpenseError,
  useIdempotentExpenseWrite,
} from "../../lib/commands/shared-expenses";
import { useHouseholdSpace } from "../../lib/queries/spaces";
import { ReceivedPayments } from "../settlements";
import { useSettlementIdentity } from "../../lib/queries/settlements";
import { useWriteMutation } from "../../lib/use-write-mutation";
import { useQueryClient } from "@tanstack/react-query";
import { Alert, Button, Card, EmptyState, Icon } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useCallback, useEffect, useRef, useState } from "react";
import { PageHeader } from "../../layout/page-header";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import { useSharedExpenseInbox } from "../../lib/queries/shared-expenses";
import type { SharedExpenseInboxItem } from "../../lib/queries/shared-expenses";
import { QueryState } from "../finance";
import { formatCivilDate } from "../../lib/obligation-dates";
import { ExpenseLinks } from "./expense-links";
import { ExpenseActionDialog } from "./action-dialog";
import { actionLabel, dangerActions } from "./expense-actions";
import type { ExpenseAction } from "./expense-actions";
import "./shared-expenses.css";

const itemActions: Record<
  SharedExpenseInboxItem["action"],
  readonly ExpenseAction[]
> = {
  PAYER_RESPONSE: ["CONFIRM_PAYER", "REJECT_PAYER"],
  EDIT_RESPONSE: ["ACCEPT_EDIT", "REJECT_EDIT"],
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
  const [refreshedAt, setRefreshedAt] = useState<number>();
  const page = useRef<HTMLDivElement>(null);
  const onRecovered = useCallback(() => {
    if (!page.current) return;
    setRefreshedAt(Date.now());
    page.current.querySelector<HTMLElement>("h1")?.focus();
  }, []);
  const query = useSharedExpenseInbox(true, onRecovered, true);
  const items = query.data?.pages.flatMap((page) => page.items) ?? [];
  const [dialog, setDialog] = useState<{
    item: SharedExpenseInboxItem;
    action: ExpenseAction;
  }>();
  const expenseList = useRef<HTMLUListElement>(null);
  const resolvedAt = useRef<number>(undefined);

  useEffect(() => {
    if (refreshedAt === undefined) return;
    const timer = setTimeout(() => setRefreshedAt(undefined), 4000);
    return () => clearTimeout(timer);
  }, [refreshedAt]);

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

  function summary(payments: number | "capped" | undefined) {
    const count =
      typeof payments === "number" && query.isSuccess
        ? payments + items.length
        : undefined;
    const [title, hint] =
      payments === "capped"
        ? [t.sharedInboxManyPayments, t.sharedInboxLimitedHint]
        : count === undefined
          ? [t.sharedInboxOverview]
          : count === 0
            ? [t.sharedClear, t.sharedClearHint]
            : [t.sharedReview, t.sharedInboxIntro];
    return (
      <div className="shared-panel shared-inbox">
        <Icon name={count === 0 ? "check" : "inbox"} />
        <div>
          <h2>{title}</h2>
          {hint && <p>{hint}</p>}
        </div>
        {count !== undefined && count > 0 && (
          <span className="shared-inbox__count">
            {count}
            {query.hasNextPage && "+"}
          </span>
        )}
      </div>
    );
  }
  return (
    <div className="shared-page" ref={page}>
      <PageHeader actions={null} back={timeZone ? "home" : "household"}>
        {timeZone ? t.settlementInbox : t.sharedInbox}
      </PageHeader>
      {timeZone ? (
        <ReceivedPayments timeZone={timeZone} summary={summary} />
      ) : (
        summary(0)
      )}
      <section className="shared-section">
        <h2>{t.sharedExpenses}</h2>
        <div className="shared-recovered" role="status">
          {refreshedAt !== undefined && query.isSuccess
            ? t.settlementInboxRefreshed
            : ""}
        </div>
        <QueryState query={query} layout="cards" />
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
            onClick={() => {
              setRefreshedAt(undefined);
              void query.fetchNextPage();
            }}
          >
            {t.sharedInboxMore}
          </Button>
        )}
      </section>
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

function ReviewChip({ action }: { action: SharedExpenseInboxItem["action"] }) {
  const { t } = useI18n();
  const labels = {
    PAYER_RESPONSE: t.sharedReviewPayer,
    EDIT_RESPONSE: t.sharedEdited,
    ALLOCATION_RESPONSE: t.sharedReviewShare,
    ALLOCATION_VOID_CONFIRMATION: t.sharedReviewVoid,
    GIFT_CONFIRMATION: t.sharedReviewGift,
    ADMIN_VOID_CONFIRMATION: t.sharedReviewClose,
  };
  return (
    <span className="shared-chip shared-chip--wait">
      <Icon name="clock" />
      {labels[action]}
    </span>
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
    EDIT_RESPONSE: t.sharedEditRespond,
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
      <ReviewChip action={item.replacedBy ? "EDIT_RESPONSE" : item.action} />
      <header className="shared-card__header">
        <h3>{item.description}</h3>
        <time className="shared-card__meta" dateTime={item.expenseDate}>
          {formatCivilDate(item.expenseDate, locale)}
        </time>
      </header>
      {item.adjustmentOf && (
        <span className="shared-card__meta">{t.settlementAdjustmentLabel}</span>
      )}
      {item.action === "EDIT_RESPONSE" &&
      item.previousDate &&
      item.previousTotalMinor ? (
        <dl className="shared-comparison">
          <div>
            <dt>{t.sharedBefore}</dt>
            <dd>
              {item.previousDescription} ·{" "}
              {formatCivilDate(item.previousDate, locale)}
            </dd>
            <dd>
              {t.sharedExpenseTotal}{" "}
              {renderMoney(item.previousTotalMinor, locale)}
            </dd>
            <dd>
              {t.sharedReviewShare}{" "}
              {renderMoney(item.previousAllocationMinor ?? "0", locale)}
            </dd>
          </div>
          <div>
            <dt>{t.sharedAfter}</dt>
            <dd>
              {item.description} · {formatCivilDate(item.expenseDate, locale)}
            </dd>
            <dd>
              {t.sharedExpenseTotal} {renderMoney(total, locale)}
            </dd>
            <dd>
              {t.sharedReviewShare} {renderMoney(share, locale)}
            </dd>
          </div>
        </dl>
      ) : (
        <p className="shared-card__total">{renderMoney(total, locale)}</p>
      )}
      <p className="shared-card__meta">
        {item.action === "PAYER_RESPONSE"
          ? `${t.sharedRegisteredBy} · ${item.displayName ?? t.householdUnnamedMember}`
          : t.sharedExpensePaidBy.replace(
              "{name}",
              () => item.displayName ?? t.householdUnnamedMember,
            )}
      </p>
      <p className="shared-prompt">{prompt}</p>
      <ExpenseLinks expense={item} />
      <div className="shared-actions">
        {itemActions[item.action].map((action) => (
          <Button
            key={action}
            icon={dangerActions.has(action) ? "close" : "check"}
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
  const mutation = useWriteMutation({
    mutationFn: () =>
      write(
        `inbox-confirm:${item.expenseId}:${item.action}`,
        { action: item.action },
        async (key) => {
          await confirmInboxItem(item, key);
        },
      ),
    onSuccess: async () => {
      onResolved();
      await invalidateSharedExpenses(client, item.householdId, "ledger");
    },
  });
  return (
    <Card className="shared-card">
      <ReviewChip action={item.action} />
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
        icon="check"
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
