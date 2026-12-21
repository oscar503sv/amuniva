import type { ApiSchemas } from "@amuniva/api-client";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import { moneyStringToMinor } from "../../lib/money";

type Account = ApiSchemas["Account"];

export function AccountFunds({ account }: { account: Account }) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const money = (amount: string) =>
    renderMoney(
      moneyStringToMinor(amount, account.currency),
      locale,
      account.currency,
    );
  const fields: [string, string][] = [[t.balance, account.balance]];
  if (account.earmarked != null && account.available != null) {
    fields.push(
      [t.goalEarmarked, account.earmarked],
      [t.goalAvailable, account.available],
    );
  }
  return (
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
