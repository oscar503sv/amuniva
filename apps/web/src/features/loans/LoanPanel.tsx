import type { ApiSchemas } from "@amuniva/api-client";
import { Alert, Button, Icon, EmptyState } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import { useMoneyFormat } from "../../lib/privacy";
import { useAccounts } from "../../lib/queries/accounts";
import { useCategories } from "../../lib/queries/categories";
import { useLoan, useLoanSchedule } from "../../lib/queries/loans";
import { formatCivilDate } from "../../lib/obligation-dates";
import { moneyStringToMinor } from "../../lib/money";
import { QueryState } from "../finance";
import { AccountActions } from "../accounts";
import type { AccountManagementAction } from "../accounts";
import { LoanDisbursementDialog } from "./LoanDisbursementDialog";
import { LoanEditDialog } from "./LoanEditDialog";
import { LoanPaymentDialog } from "./LoanPaymentDialog";
import "./loans.css";

type Account = ApiSchemas["Account"];

export function LoanPanel({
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
  const loanQuery = useLoan(spaceId, account.id, true);
  const accountsQuery = useAccounts(spaceId, "ACTIVE");
  const categoriesQuery = useCategories(spaceId, "EXPENSE");
  const [scheduleOpen, setScheduleOpen] = useState(false);
  const schedule = useLoanSchedule(spaceId, account.id, scheduleOpen);
  const [dialog, setDialog] = useState<"pay" | "disbursement" | "edit">();
  const [announcement, setAnnouncement] = useState<Message>();
  const announcementRef = useRef<HTMLSpanElement>(null);
  const suggestEdit = announcement === "loanDisbursementSavedReview";
  useEffect(() => {
    // The original trigger can disappear when the balance crosses zero or the edit is saved.
    if (suggestEdit || document.activeElement === document.body) {
      announcementRef.current?.focus();
    }
  }, [announcement, suggestEdit]);
  const archived = account.status !== "ACTIVE";
  const loan = loanQuery.data;
  const currency = loan?.currency ?? account.currency;
  const money = (decimal: string) =>
    renderMoney(moneyStringToMinor(decimal, currency), locale, currency);
  const pendingMinor = loan
    ? BigInt(moneyStringToMinor(loan.pendingBalance, currency))
    : 0n;
  const pendingLabel =
    pendingMinor < 0n ? t.loanCreditBalance : t.loanPendingBalance;
  const pendingValue =
    pendingMinor < 0n ? (-pendingMinor).toString() : pendingMinor.toString();
  const percentValue = loan
    ? Math.min(100, Math.max(0, Number(loan.paidPercentage) || 0))
    : 0;

  if (!loan) {
    return (
      <div className="loan-panel">
        <p className="account-kind">
          <Icon name="card" />
          {t[account.type]}
        </p>
        <QueryState query={loanQuery} layout="card" />
      </div>
    );
  }

  function openDisbursement() {
    setAnnouncement(undefined);
    setDialog("disbursement");
  }

  const hasPendingDebt = pendingMinor > 0n;
  const additionalDisbursement: AccountManagementAction = {
    id: "disbursement",
    label: t.loanRegisterAdditionalDisbursement,
    icon: "plus",
    disabled: archived,
    onSelect: openDisbursement,
  };
  const announcementId = `loan-announcement-${account.id}`;
  const successText = announcement && (
    <span id={announcementId} tabIndex={-1} ref={announcementRef}>
      {t[announcement]}
    </span>
  );

  return (
    <div className="loan-panel">
      <Alert tone="success">
        {suggestEdit ? (
          <div
            className="loan-review"
            role="group"
            aria-labelledby={announcementId}
          >
            {successText}
            <Button variant="secondary" onClick={() => setDialog("edit")}>
              {t.loanEditDetails}
            </Button>
          </div>
        ) : (
          successText
        )}
      </Alert>
      <p className="account-kind">
        <Icon name="card" />
        {t[account.type]} · {archived ? t.archived : t.active}
      </p>
      <section
        className="loan-hero"
        aria-labelledby={`loan-balance-${account.id}`}
      >
        <div>
          <h3 id={`loan-balance-${account.id}`}>{pendingLabel}</h3>
          <p className="loan-hero__amount">
            {renderMoney(pendingValue, locale, currency)}
          </p>
        </div>
        <div className="loan-progress">
          <div className="loan-progress__label">
            <span>{t.loanProgress}</span>
            <strong>
              {loan.paidPercentage}% {t.loanPaid}
            </strong>
          </div>
          <progress
            max={100}
            value={percentValue}
            aria-label={t.loanProgress}
            aria-valuetext={`${loan.paidPercentage}% ${t.loanPaid}`}
          />
        </div>
      </section>
      <div>
        <h3 className="loan-paid-title" id={`loan-paid-${account.id}`}>
          {t.loanPaidTotals}
        </h3>
        <dl className="loan-paid" aria-labelledby={`loan-paid-${account.id}`}>
          <div>
            <dt>{t.loanPrincipal}</dt>
            <dd>{money(loan.principalPaid)}</dd>
          </div>
          <div>
            <dt>{t.loanInterest}</dt>
            <dd>{money(loan.interestPaid)}</dd>
          </div>
          <div>
            <dt>{t.loanFees}</dt>
            <dd>{money(loan.feesPaid)}</dd>
          </div>
        </dl>
      </div>
      <dl className="loan-facts">
        <div>
          <dt>{t.loanCreditor}</dt>
          <dd>{loan.creditor}</dd>
        </div>
        <div>
          <dt>{t.loanOriginalAmount}</dt>
          <dd>{money(loan.originalAmount)}</dd>
        </div>
        <div>
          <dt>{t.loanAnnualRate}</dt>
          <dd>{loan.annualRate !== null ? `${loan.annualRate}%` : "—"}</dd>
        </div>
        <div>
          <dt>{t.loanTermMonths}</dt>
          <dd>{loan.termMonths ?? "—"}</dd>
        </div>
        <div>
          <dt>{t.loanInstallment}</dt>
          <dd>{loan.installment ? money(loan.installment) : "—"}</dd>
        </div>
        <div>
          <dt>{t.loanPaymentDay}</dt>
          <dd>{loan.paymentDay ?? "—"}</dd>
        </div>
        <div>
          <dt>{t.loanStartDate}</dt>
          <dd>
            {loan.startDate ? formatCivilDate(loan.startDate, locale) : "—"}
          </dd>
        </div>
        <div>
          <dt>{t.loanRemainingInstallments}</dt>
          <dd>{loan.remainingInstallments}</dd>
        </div>
        <div>
          <dt>{t.loanNextPayment}</dt>
          <dd>{money(loan.suggestedInstallment)}</dd>
        </div>
        <div>
          <dt>{t.loanNextPaymentDate}</dt>
          <dd>
            {loan.nextPaymentDate
              ? formatCivilDate(loan.nextPaymentDate, locale)
              : t.loanNoNextPayment}
          </dd>
        </div>
      </dl>
      {archived && <p className="loan-hint">{t.loanArchivedHint}</p>}
      <AccountActions
        domainActions={[
          <Button
            key="pay"
            disabled={archived}
            onClick={() => {
              setAnnouncement(undefined);
              setDialog("pay");
            }}
          >
            {t.loanRegisterPayment}
          </Button>,
          ...(hasPendingDebt
            ? []
            : [
                <Button
                  key="disbursement"
                  variant="secondary"
                  disabled={archived}
                  onClick={openDisbursement}
                >
                  {t.loanRegisterDisbursement}
                </Button>,
              ]),
          archived ? (
            <Button key="charge" variant="secondary" icon="plus" disabled>
              {t.loanRegisterCharge}
            </Button>
          ) : (
            <Link
              key="charge"
              className="ui-button ui-button--secondary"
              to="/app/movements/new"
              search={{ type: "EXPENSE", accountId: account.id }}
            >
              <span className="ui-button__label">
                <Icon name="plus" />
                {t.loanRegisterCharge}
              </span>
            </Link>
          ),
          <Button
            key="edit"
            variant="secondary"
            onClick={() => {
              setAnnouncement(undefined);
              setDialog("edit");
            }}
          >
            {t.loanEditDetails}
          </Button>,
        ]}
        managementActions={
          hasPendingDebt
            ? [additionalDisbursement, ...managementActions]
            : managementActions
        }
      />
      <details
        className="loan-schedule"
        onToggle={(event) => {
          if (event.currentTarget.open) setScheduleOpen(true);
        }}
      >
        <summary>{t.loanSchedule}</summary>
        <div className="loan-schedule__body">
          <p className="loan-hint">{t.loanScheduleNote}</p>
          {schedule.isPending || schedule.isError ? (
            <QueryState
              query={schedule}
              layout="list"
              loadingLabel={t.loanScheduleLoading}
              fallback="loanScheduleError"
            />
          ) : schedule.data.rows.length === 0 ? (
            <EmptyState icon="calendar" title={t.loanScheduleEmpty} />
          ) : (
            <div
              className="loan-schedule__scroll"
              role="region"
              aria-label={t.loanSchedule}
              // eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- Allow keyboard scrolling of the table region.
              tabIndex={0}
            >
              <table className="loan-schedule__table">
                <caption className="visually-hidden">{t.loanSchedule}</caption>
                <thead>
                  <tr>
                    <th scope="col">{t.loanScheduleNumber}</th>
                    <th scope="col">{t.loanScheduleDate}</th>
                    <th scope="col">{t.loanSchedulePayment}</th>
                    <th scope="col">{t.loanPrincipal}</th>
                    <th scope="col">{t.loanInterest}</th>
                    <th scope="col">{t.loanFees}</th>
                    <th scope="col">{t.loanScheduleBalance}</th>
                  </tr>
                </thead>
                <tbody>
                  {schedule.data.rows.map((row) => (
                    <tr key={row.number}>
                      <td>{row.number}</td>
                      <td>
                        {row.date ? formatCivilDate(row.date, locale) : "—"}
                      </td>
                      <td className="finance-money">{money(row.payment)}</td>
                      <td className="finance-money">{money(row.principal)}</td>
                      <td className="finance-money">{money(row.interest)}</td>
                      <td className="finance-money">{money(row.fees)}</td>
                      <td className="finance-money">
                        {money(row.remainingBalance)}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      </details>
      {dialog === "pay" && (
        <LoanPaymentDialog
          spaceId={spaceId}
          loanAccountId={account.id}
          currency={currency}
          timeZone={timeZone}
          accounts={accountsQuery.data ?? []}
          categories={categoriesQuery.data ?? []}
          onClose={() => setDialog(undefined)}
          onDone={(message) => {
            setDialog(undefined);
            setAnnouncement(message);
          }}
        />
      )}
      {dialog === "disbursement" && (
        <LoanDisbursementDialog
          spaceId={spaceId}
          loanAccountId={account.id}
          loan={loan}
          timeZone={timeZone}
          accounts={accountsQuery.data ?? []}
          onClose={() => setDialog(undefined)}
          onDone={(message) => {
            setDialog(undefined);
            setAnnouncement(message);
          }}
        />
      )}
      {dialog === "edit" && (
        <LoanEditDialog
          spaceId={spaceId}
          loan={loan}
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
