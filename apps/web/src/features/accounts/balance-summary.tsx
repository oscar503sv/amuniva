import type { ReactNode } from "react";
import type { ApiSchemas } from "@amuniva/api-client";
import { StatusLabel, SummaryDial } from "../../layout/finance-summary";
import { useMoneyFormat } from "../../lib/privacy";
import { useI18n } from "../../lib/i18n";
import { AccountMark } from "./account-identity";
import "./balance-summary.css";

export function AccountHeading({
  account,
}: {
  account: ApiSchemas["Account"];
}) {
  const { t } = useI18n();
  const active = account.status === "ACTIVE";
  return (
    <div className="account-heading">
      <AccountMark account={account} />
      <h2>{t[account.type]}</h2>
      <StatusLabel icon={active ? "check" : "archive"}>
        {active ? t.accountActive : t.accountArchived}
      </StatusLabel>
    </div>
  );
}

export function RepaymentSummary({
  label,
  amount,
  progress,
  percentage,
  suffix,
}: {
  label: string;
  amount: ReactNode;
  progress: string;
  percentage: string;
  suffix: string;
}) {
  const { hidden } = useMoneyFormat();
  const percent = Math.min(100, Math.max(0, Number(percentage) || 0));
  const description = `${percentage}% ${suffix}`;
  return (
    <div className="summary-hero account-balance">
      <div>
        <h3>{label}</h3>
        <p className="summary-amount">{amount}</p>
      </div>
      <div className="repayment-progress">
        <SummaryDial percent={percent}>
          <strong>{description}</strong>
        </SummaryDial>
        {!hidden && (
          <progress
            className="visually-hidden"
            max={100}
            value={percent}
            aria-label={progress}
            aria-valuetext={description}
          />
        )}
      </div>
    </div>
  );
}
