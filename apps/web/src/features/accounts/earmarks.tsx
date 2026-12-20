import type { ApiSchemas } from "@amuniva/api-client";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import { moneyStringToMinor } from "../movement-form/amount";

type Account = ApiSchemas["Account"];

export function supportsEarmarks(account: Account) {
  return (
    account.type === "BANK" ||
    account.type === "CASH" ||
    account.type === "OTHER_ASSET"
  );
}

export function AccountFunds({
  account,
  compact = false,
}: {
  account: Account;
  compact?: boolean;
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const money = (amount: string) =>
    renderMoney(
      moneyStringToMinor(amount, account.currency),
      locale,
      account.currency,
    );
  const fields: [string, string][] = [[t.balance, account.balance]];
  if (supportsEarmarks(account)) {
    fields.push(
      [t.goalEarmarked, account.earmarked],
      [t.goalAvailable, account.available],
    );
  }
  return compact ? (
    <span className="account-funds">
      {fields.map(([label, value]) => (
        <small key={label}>
          {label} · {money(value)}
        </small>
      ))}
      {account.earmarksOverdrawn && <small>{t.goalOverdrawn}</small>}
    </span>
  ) : (
    <>
      <dl>
        {fields.map(([label, value]) => (
          <div key={label}>
            <dt>{label}</dt>
            <dd className="finance-total">{money(value)}</dd>
          </div>
        ))}
      </dl>
      {account.earmarksOverdrawn && <p role="status">{t.goalOverdrawn}</p>}
    </>
  );
}
