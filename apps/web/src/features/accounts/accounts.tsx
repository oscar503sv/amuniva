import { invalidateSpaceFinance } from "../../lib/queries/finance";
import { useMoneyFormat } from "../../lib/privacy";
import { PageHeader } from "../../layout/page-header";
import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Alert, Button, Card, EmptyState, Icon, Select } from "@amuniva/ui";
import type { DialogHandle } from "@amuniva/ui";
import { useRef, useState } from "react";
import { usdMinor } from "../../lib/format";
import { useI18n } from "../../lib/i18n";
import { useAccount, useAccounts } from "../../lib/queries/accounts";
import { errorMessage, missingResource } from "../../lib/errors";
import {
  FinanceDialog,
  FinanceDialogActions,
  PersonalSpace,
  QueryState,
  ResourceNotFound,
} from "../finance";
import { History } from "../activity/activity";
import { AccountFunds } from "./earmarks";
import { BalanceAdjustmentForm } from "./balance-adjustment";
import { AccountForm } from "./account-form";
import { AccountActions } from "./account-actions";
import type { AccountManagementAction } from "./account-actions";
import { CreditCardVisual } from "./credit-card-visual";
import { CardInstallmentsPanel } from "./card-installments";
import { CreateCardObligationDialog } from "../obligations/create-card-obligation-dialog";
import { LoanPanel } from "../loans/LoanPanel";
import { isLoanAccountType } from "../loans/form";
import { ReceivablePanel } from "../receivables/ReceivablePanel";
import { isReceivableAccountType } from "../receivables/form";

type Account = ApiSchemas["Account"];

export function accountTotal(
  accounts: Account[],
  classification: Account["class"],
) {
  return accounts.reduce(
    (total, account) =>
      account.class === classification
        ? total + usdMinor(account.balance)
        : total,
    0n,
  );
}

export function AccountsPage({
  create,
  archived,
  timeZone,
  onStatus,
}: {
  create?: boolean;
  archived: boolean;
  timeZone: string;
  onStatus: (archived: boolean) => void;
}) {
  const { t } = useI18n();
  return (
    <PersonalSpace
      fallback={<PageHeader actions={null}>{t.accounts}</PageHeader>}
    >
      {(spaceId, currency) => (
        <AccountsList
          create={create}
          spaceId={spaceId}
          currency={currency}
          timeZone={timeZone}
          archived={archived}
          onStatus={onStatus}
        />
      )}
    </PersonalSpace>
  );
}

function AccountsList({
  create,
  spaceId,
  currency,
  timeZone,
  archived,
  onStatus,
}: {
  spaceId: string;
  currency: string;
  timeZone: string;
  create?: boolean;
  archived: boolean;
  onStatus: (archived: boolean) => void;
}) {
  const { locale, t } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const result = useAccounts(spaceId, archived ? "ARCHIVED" : "ACTIVE");
  const [creating, setCreating] = useState(create ?? false);
  const [saved, setSaved] = useState(false);
  const saving = useRef(false);
  const dialogRef = useRef<DialogHandle>(null);
  const retryWait = useRetryWait();
  const attempt = useRef<{ fingerprint: string; key: string } | undefined>(
    undefined,
  );
  return (
    <>
      <PageHeader
        actions={
          <Button
            icon="plus"
            onClick={() => {
              setSaved(false);
              setCreating(true);
            }}
          >
            {t.createAccount}
          </Button>
        }
      >
        {t.accounts}
      </PageHeader>
      <div className="finance-toolbar account-controls">
        <label>
          {t.accountStatus}
          <Select
            value={archived ? "ARCHIVED" : "ACTIVE"}
            onChange={(event) => onStatus(event.target.value === "ARCHIVED")}
          >
            <option value="ACTIVE">{t.active}</option>
            <option value="ARCHIVED">{t.archived}</option>
          </Select>
        </label>
      </div>
      <Alert tone="success">{saved ? t.accountSaved : undefined}</Alert>
      <QueryState query={result} />
      {result.isSuccess && result.data.length === 0 && (
        <Card>
          <EmptyState
            icon="wallet"
            title={archived ? t.noArchived : t.noAccounts}
            description={archived ? t.archivedEmptyHint : t.accountsEmptyHint}
            action={
              archived ? (
                <Button variant="secondary" onClick={() => onStatus(false)}>
                  {t.active}
                </Button>
              ) : (
                <Button
                  onClick={() => {
                    setSaved(false);
                    setCreating(true);
                  }}
                >
                  {t.createFirstAccount}
                </Button>
              )
            }
          />
        </Card>
      )}
      {!!result.data?.length && (
        <div className="finance-grid">
          {(["ASSET", "LIABILITY"] as const).map((classification) => {
            const group = result.data.filter(
              (account) => account.class === classification,
            );
            return (
              <Card key={classification} className="account-group">
                <h2>
                  <Icon name={classification === "ASSET" ? "wallet" : "card"} />
                  {classification === "ASSET" ? t.assets : t.debts}
                </h2>
                <p className="finance-total">
                  {renderMoney(
                    accountTotal(group, classification).toString(),
                    locale,
                    currency,
                  )}
                </p>
                <ul className="ui-list">
                  {group.map((account) => (
                    <li key={account.id}>
                      <Link
                        className="ui-row"
                        to="/app/accounts/$accountId"
                        params={{ accountId: account.id }}
                      >
                        <span>
                          <strong>{account.name}</strong>
                          <small>{t[account.type]}</small>
                        </span>
                        <AccountFunds account={account} compact />
                      </Link>
                    </li>
                  ))}
                </ul>
              </Card>
            );
          })}
        </div>
      )}
      {creating && (
        <FinanceDialog
          title={t.createAccount}
          ref={dialogRef}
          canClose={() => !saving.current}
          onClose={() => setCreating(false)}
        >
          <AccountForm
            submittingRef={saving}
            retryWait={retryWait}
            attempt={attempt}
            spaceId={spaceId}
            timeZone={timeZone}
            currency={currency}
            onSaved={() => {
              dialogRef.current?.close(() => {
                if (archived) onStatus(false);
                setCreating(false);
                setSaved(true);
              });
            }}
          />
        </FinanceDialog>
      )}
    </>
  );
}

export function AccountPage({
  accountId,
  timeZone,
}: {
  accountId: string;
  timeZone: string;
}) {
  const { t } = useI18n();
  return (
    <PersonalSpace fallback={<PageHeader>{t.accounts}</PageHeader>}>
      {(spaceId) => (
        <AccountDetail
          key={accountId}
          spaceId={spaceId}
          accountId={accountId}
          timeZone={timeZone}
        />
      )}
    </PersonalSpace>
  );
}

function AccountDetail({
  spaceId,
  accountId,
  timeZone,
}: {
  spaceId: string;
  accountId: string;
  timeZone: string;
}) {
  const { t } = useI18n();
  const result = useAccount(spaceId, accountId);
  const account = result.data;
  const isActiveCard =
    account?.type === "CREDIT_CARD" && account?.status === "ACTIVE";
  const client = useQueryClient();
  const [panel, setPanel] = useState<"edit" | "status" | "adjust">();
  const [saved, setSaved] = useState<"account" | "adjustment">();
  const [creatingObligation, setCreatingObligation] = useState(false);
  const [obligationSaved, setObligationSaved] = useState(false);
  const saving = useRef(false);
  const dialogRef = useRef<DialogHandle>(null);
  const retryWait = useRetryWait();
  const editWait = useRetryWait();
  const adjustmentWait = useRetryWait();
  const correctionAttempt = useRef<
    { fingerprint: string; key: string } | undefined
  >(undefined);
  const adjustmentAttempt = useRef<
    { fingerprint: string; key: string } | undefined
  >(undefined);
  const mutation = useMutation({
    mutationFn: async (archive: boolean) =>
      unwrap(
        await apiClient.POST(
          archive
            ? "/api/v1/spaces/{spaceId}/accounts/{accountId}/archive"
            : "/api/v1/spaces/{spaceId}/accounts/{accountId}/reactivate",
          { params: { path: { spaceId, accountId } } },
        ),
      ),
    onError: retryWait.block,
    onSuccess: async () => {
      await invalidateSpaceFinance(client, spaceId);
      dialogRef.current?.close(() => {
        setPanel(undefined);
        setSaved("account");
      });
    },
  });
  if (missingResource(result.error))
    return (
      <ResourceNotFound
        back={
          <Link
            className="ui-button ui-button--secondary"
            to="/app/accounts"
            search={{ status: undefined }}
          >
            {t.accounts}
          </Link>
        }
      />
    );
  if (!account)
    return (
      <>
        <PageHeader>{t.accounts}</PageHeader>
        <QueryState query={result} />
      </>
    );
  const card = account.creditCard;
  const archive = account.status === "ACTIVE";
  const statusAction = archive ? t.archive : t.reactivate;
  const managementActions: AccountManagementAction[] = [
    {
      id: "edit",
      label: t.editAccount,
      icon: "edit",
      onSelect: () => {
        setSaved(undefined);
        setPanel("edit");
      },
    },
    {
      id: "status",
      label: statusAction,
      icon: archive ? "archive" : "resume",
      tone: archive ? "danger" : undefined,
      onSelect: () => {
        mutation.reset();
        setSaved(undefined);
        setPanel("status");
      },
    },
  ];
  if (
    archive &&
    !account.openingBalanceEditable &&
    !isLoanAccountType(account.type)
  ) {
    managementActions.splice(1, 0, {
      id: "adjust",
      label: t.adjustBalance,
      icon: "wallet",
      onSelect: () => {
        setSaved(undefined);
        setPanel("adjust");
      },
    });
  }
  return (
    <>
      <PageHeader
        actions={
          archive &&
          !isLoanAccountType(account.type) &&
          !isReceivableAccountType(account.type) ? (
            <Link
              className="ui-button ui-button--primary"
              to="/app/movements/new"
              search={{ accountId: account.id }}
            >
              <span className="ui-button__label">
                <Icon name="plus" />
                {t.newMovement}
              </span>
            </Link>
          ) : null
        }
        breadcrumb={
          <Link to="/app/accounts" search={{ status: undefined }}>
            {t.accounts}
          </Link>
        }
      >
        {account.name}
      </PageHeader>
      <QueryState query={result} />
      <Alert tone="success">
        {saved === "adjustment"
          ? t.adjustmentSaved
          : saved
            ? t.accountSaved
            : obligationSaved
              ? t.obligationsSaved
              : undefined}
      </Alert>
      <div className="finance-grid">
        <Card
          className={
            card
              ? "account-credit-card"
              : isLoanAccountType(account.type) ||
                  isReceivableAccountType(account.type)
                ? "account-loan"
                : "account-detail"
          }
        >
          {isReceivableAccountType(account.type) ? (
            <ReceivablePanel
              account={account}
              spaceId={spaceId}
              timeZone={timeZone}
              managementActions={managementActions}
            />
          ) : isLoanAccountType(account.type) ? (
            <LoanPanel
              account={account}
              spaceId={spaceId}
              timeZone={timeZone}
              managementActions={managementActions}
            />
          ) : (
            <>
              {card ? (
                <>
                  <CreditCardVisual
                    name={account.name}
                    currency={account.currency}
                    color={card.color ?? "green"}
                    debt={usdMinor(account.balance)}
                    limit={card.limit === null ? null : usdMinor(card.limit)}
                    statementDay={card.statementDay}
                    paymentDueDay={card.paymentDueDay}
                  />
                  {!archive && <p className="account-kind">{t.archived}</p>}
                </>
              ) : (
                <>
                  <p className="account-kind">
                    <Icon
                      name={account.class === "ASSET" ? "wallet" : "card"}
                    />
                    {t[account.type]} · {archive ? t.active : t.archived}
                  </p>
                  <AccountFunds account={account} />
                </>
              )}
              <AccountActions
                domainActions={
                  archive && account.type === "CREDIT_CARD"
                    ? [
                        <Link
                          key="pay-card"
                          className="ui-button ui-button--secondary"
                          to="/app/movements/new"
                          search={{
                            type: "CARD_PAYMENT",
                            accountId: account.id,
                          }}
                        >
                          <span className="ui-button__label">
                            <Icon name="card" />
                            {t.payCard}
                          </span>
                        </Link>,
                        ...(isActiveCard && !account.paymentObligationId
                          ? [
                              <Button
                                key="create-obligation"
                                variant="secondary"
                                onClick={() => {
                                  setSaved(undefined);
                                  setObligationSaved(false);
                                  setCreatingObligation(true);
                                }}
                              >
                                {t.createCardObligation}
                              </Button>,
                            ]
                          : []),
                      ]
                    : []
                }
                managementActions={managementActions}
              />
            </>
          )}
          {card && (
            <CardInstallmentsPanel account={account} spaceId={spaceId} />
          )}
        </Card>
        <Card>
          <h2>{t.activity}</h2>
          <History
            spaceId={spaceId}
            timeZone={timeZone}
            accountId={accountId}
          />
        </Card>
      </div>
      {creatingObligation && (
        <CreateCardObligationDialog
          spaceId={spaceId}
          account={account}
          timeZone={timeZone}
          onClose={() => setCreatingObligation(false)}
          onDone={() => {
            setCreatingObligation(false);
            setObligationSaved(true);
          }}
        />
      )}
      {panel && (
        <FinanceDialog
          privateMovement={panel === "adjust"}
          title={
            panel === "edit"
              ? t.editAccount
              : panel === "adjust"
                ? t.adjustBalance
                : statusAction
          }
          focusKey={panel === "status" ? panel : undefined}
          ref={dialogRef}
          closeDisabled={mutation.isPending}
          canClose={() => !saving.current}
          onClose={() => setPanel(undefined)}
        >
          {panel === "edit" ? (
            <AccountForm
              submittingRef={saving}
              retryWait={editWait}
              attempt={correctionAttempt}
              account={account}
              spaceId={spaceId}
              timeZone={timeZone}
              onSaved={() => {
                dialogRef.current?.close(() => {
                  setPanel(undefined);
                  setSaved("account");
                });
              }}
            />
          ) : panel === "adjust" ? (
            <BalanceAdjustmentForm
              account={account}
              spaceId={spaceId}
              timeZone={timeZone}
              submittingRef={saving}
              attemptRef={adjustmentAttempt}
              wait={adjustmentWait}
              onSaved={() => {
                dialogRef.current?.close(() => {
                  setPanel(undefined);
                  setSaved("adjustment");
                });
              }}
            />
          ) : (
            <>
              <p>{account.name}</p>
              <Alert>
                {mutation.isError && !retryWait.wait
                  ? t[errorMessage(mutation.error)]
                  : undefined}
              </Alert>
              <RetryWait wait={retryWait.wait} />
              <FinanceDialogActions>
                <Button
                  variant={archive ? "danger" : "primary"}
                  busy={mutation.isPending}
                  disabled={retryWait.blocked}
                  onClick={() => {
                    if (retryWait.blocked || mutation.isPending) return;
                    retryWait.clear();
                    mutation.mutate(archive);
                  }}
                >
                  {t.confirm}
                </Button>
              </FinanceDialogActions>
            </>
          )}
        </FinanceDialog>
      )}
    </>
  );
}
