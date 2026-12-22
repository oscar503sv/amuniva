import type { ApiSchemas } from "@amuniva/api-client";
import { Icon } from "@amuniva/ui";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import { moneyStringToMinor } from "../../lib/money";

import { useMyHomeFunds } from "../../lib/queries/household-goals";
import { useHouseholdSpace } from "../../lib/queries/spaces";
import { QueryState } from "../finance";
export function AccountFunds({
  account,
  spaceId,
}: {
  spaceId: string;
  account: ApiSchemas["Account"];
}) {
  const { t, locale } = useI18n();
  const home = useHouseholdSpace();
  const funds = useMyHomeFunds(spaceId, !!home.data);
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
      {home.data && <QueryState query={funds} layout="list" />}
      {home.data &&
        funds.data
          ?.filter((r) => r.accountId === account.id && r.reserved !== "0.00")
          .map((r) => (
            <p key={r.goalId}>
              {t.householdGoals} · {r.goalName} · {money(r.reserved)}
            </p>
          ))}
      {account.earmarksOverdrawn && (
        <p className="account-warning" role="status">
          <Icon name="alert" />
          {t.goalOverdrawn}
        </p>
      )}
    </>
  );
}
