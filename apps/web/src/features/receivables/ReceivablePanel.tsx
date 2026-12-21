import type { ApiSchemas } from "@amuniva/api-client";
import { Alert, Button, Icon } from "@amuniva/ui";
import { useState } from "react";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import { useMoneyFormat } from "../../lib/privacy";
import { useAccounts } from "../../lib/queries/accounts";
import { useCategories } from "../../lib/queries/categories";
import { useReceivable } from "../../lib/queries/receivables";
import { QueryState } from "../finance";
import { moneyStringToMinor } from "../../lib/money";
import { todayInTimeZone } from "../../lib/effective-date";
import { formatCivilDate } from "../../lib/obligation-dates";
import { AccountActions, RepaymentSummary } from "../accounts";
import type { AccountManagementAction } from "../accounts";
import { ReceivableCollectionDialog } from "./ReceivableCollectionDialog";
import { ReceivableEditDialog } from "./ReceivableEditDialog";
import { ReceivableForgiveDialog } from "./ReceivableForgiveDialog";
import { ReceivableLendingDialog } from "./ReceivableLendingDialog";
import "./receivables.css";

type Account = ApiSchemas["Account"];

export function ReceivablePanel({
  account,
  spaceId,
  timeZone,
  managementActions,
}: {
  account: Account;
  spaceId: string;
  timeZone: string;
  managementActions: AccountManagementAction[];
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const receivableQuery = useReceivable(spaceId, account.id, true);
  const accountsQuery = useAccounts(spaceId, "ACTIVE");
  const incomeCategoriesQuery = useCategories(spaceId, "INCOME");
  const expenseCategoriesQuery = useCategories(spaceId, "EXPENSE");
  const [dialog, setDialog] = useState<
    "collect" | "lend" | "forgive" | "edit"
  >();
  const [announcement, setAnnouncement] = useState<Message>();
  const archived = account.status !== "ACTIVE";
  const receivable = receivableQuery.data;
  const currency = receivable?.currency ?? account.currency;
  const money = (decimal: string) =>
    renderMoney(moneyStringToMinor(decimal, currency), locale, currency);
  const today = todayInTimeZone(timeZone);
  if (!receivable) {
    return (
      <div className="receivable-panel">
        <QueryState query={receivableQuery} layout="card" />
      </div>
    );
  }

  const overdue =
    receivable.expectedDate !== null && receivable.expectedDate < today;

  return (
    <div className="receivable-panel">
      <Alert tone="success">
        {announcement && !dialog ? t[announcement] : undefined}
      </Alert>
      <RepaymentSummary
        label={t.receivablePendingBalance}
        amount={money(receivable.pendingBalance)}
        progress={t.receivableProgress}
        percentage={receivable.collectedPercentage}
        suffix={t.receivableCollected}
      />
      <dl className="account-breakdown">
        <div>
          <dt>{t.receivablePrincipal}</dt>
          <dd>{money(receivable.principalCollected)}</dd>
        </div>
        <div>
          <dt>{t.receivableInterest}</dt>
          <dd>{money(receivable.interestCollected)}</dd>
        </div>
        <div>
          <dt>{t.receivableForgiven}</dt>
          <dd>{money(receivable.forgivenAmount)}</dd>
        </div>
      </dl>
      <dl className="account-facts">
        <div>
          <dt>{t.receivableDebtor}</dt>
          <dd>{receivable.debtor}</dd>
        </div>
        <div>
          <dt>{t.receivableOriginalAmount}</dt>
          <dd>{money(receivable.originalAmount)}</dd>
        </div>
        <div>
          <dt>{t.receivableExpectedDate}</dt>
          <dd>
            {receivable.expectedDate
              ? formatCivilDate(receivable.expectedDate, locale)
              : "—"}
          </dd>
        </div>
        <div>
          <dt>{t.receivableNote}</dt>
          <dd>{receivable.note ?? "—"}</dd>
        </div>
      </dl>
      {overdue && (
        <p className="receivable-overdue" role="status">
          <Icon name="alert" />
          {t.receivableOverdue}
        </p>
      )}
      {archived && (
        <p className="receivable-hint">{t.receivableArchivedHint}</p>
      )}
      <AccountActions
        domainActions={[
          <Button
            key="collect"
            disabled={archived}
            onClick={() => {
              setAnnouncement(undefined);
              setDialog("collect");
            }}
          >
            {t.receivableRegisterCollection}
          </Button>,
          <Button
            key="lend"
            variant="secondary"
            disabled={archived}
            onClick={() => {
              setAnnouncement(undefined);
              setDialog("lend");
            }}
          >
            {t.receivableLendMore}
          </Button>,
          <Button
            key="forgive"
            variant="secondary"
            disabled={archived}
            onClick={() => {
              setAnnouncement(undefined);
              setDialog("forgive");
            }}
          >
            {t.receivableForgive}
          </Button>,
          <Button
            key="edit"
            variant="secondary"
            onClick={() => {
              setAnnouncement(undefined);
              setDialog("edit");
            }}
          >
            {t.receivableEditDetails}
          </Button>,
        ]}
        managementActions={managementActions}
      />
      {dialog === "collect" && (
        <ReceivableCollectionDialog
          spaceId={spaceId}
          receivableAccountId={account.id}
          pendingBalance={receivable.pendingBalance}
          currency={currency}
          timeZone={timeZone}
          accounts={accountsQuery.data ?? []}
          categories={incomeCategoriesQuery.data ?? []}
          onClose={() => setDialog(undefined)}
          onDone={(message) => {
            setDialog(undefined);
            setAnnouncement(message);
          }}
        />
      )}
      {dialog === "lend" && (
        <ReceivableLendingDialog
          spaceId={spaceId}
          receivableAccountId={account.id}
          currency={currency}
          timeZone={timeZone}
          accounts={accountsQuery.data ?? []}
          onClose={() => setDialog(undefined)}
          onDone={(message) => {
            setDialog(undefined);
            setAnnouncement(message);
          }}
        />
      )}
      {dialog === "forgive" && (
        <ReceivableForgiveDialog
          spaceId={spaceId}
          receivableAccountId={account.id}
          pendingBalance={receivable.pendingBalance}
          currency={currency}
          timeZone={timeZone}
          categories={expenseCategoriesQuery.data ?? []}
          onClose={() => setDialog(undefined)}
          onDone={(message) => {
            setDialog(undefined);
            setAnnouncement(message);
          }}
        />
      )}
      {dialog === "edit" && (
        <ReceivableEditDialog
          spaceId={spaceId}
          receivable={receivable}
          onClose={() => setDialog(undefined)}
          onDone={(message) => {
            setDialog(undefined);
            setAnnouncement(message);
          }}
        />
      )}
    </div>
  );
}
