import type { ApiSchemas } from "@amuniva/api-client";
import { Icon } from "@amuniva/ui";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import { moneyStringToMinor } from "../../lib/money";

export function AccountFunds({ account }: { account: ApiSchemas["Account"] }) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const money = (amount: string) =>
    renderMoney(
      moneyStringToMinor(amount, account.currency),
      locale,
      account.currency,
    );
  return (
    <>
      <dl className="summary-hero account-balance">
        <div>
          <dt>{t.balance}</dt>
          <dd className="summary-amount">{money(account.balance)}</dd>
        </div>
      </dl>
      {account.earmarked != null && account.available != null && (
        <dl className="account-breakdown">
          <div>
            <dt>{t.goalEarmarked}</dt>
            <dd>{money(account.earmarked)}</dd>
          </div>
          <div>
            <dt>{t.goalAvailable}</dt>
            <dd>{money(account.available)}</dd>
          </div>
        </dl>
      )}
      {account.earmarksOverdrawn && (
        <p className="account-warning" role="status">
          <Icon name="alert" />
          {t.goalOverdrawn}
        </p>
      )}
    </>
  );
}
