import { Card } from "@amuniva/ui";
import { useI18n } from "../lib/i18n";
import { formatMoney } from "../lib/format";
import { useAccounts } from "../lib/queries/accounts";
import { accountTotal } from "./accounts/accounts";
import { BudgetOverview } from "./budgets/budgets";
import { History } from "./activity/activity";
import { PersonalSpace, QueryState } from "./finance";

export function Overview({ timeZone }: { timeZone: string }) {
  return (
    <PersonalSpace>
      {(spaceId, currency) => (
        <OverviewContent
          spaceId={spaceId}
          currency={currency}
          timeZone={timeZone}
        />
      )}
    </PersonalSpace>
  );
}

function OverviewContent({
  spaceId,
  currency,
  timeZone,
}: {
  spaceId: string;
  currency: string;
  timeZone: string;
}) {
  const { t, locale } = useI18n();
  const result = useAccounts(spaceId);
  const accounts = result.data?.filter(
    ({ includeInOverview }) => includeInOverview,
  );
  return (
    <>
      <QueryState query={result} />
      {accounts && (
        <dl className="finance-grid">
          <div>
            <dt>{t.overviewAssets}</dt>
            <dd className="finance-total">
              {formatMoney(
                accountTotal(accounts, "ASSET").toString(),
                locale,
                currency,
              )}
            </dd>
          </div>
          <div>
            <dt>{t.overviewDebts}</dt>
            <dd className="finance-total">
              {formatMoney(
                accountTotal(accounts, "LIABILITY").toString(),
                locale,
                currency,
              )}
            </dd>
          </div>
        </dl>
      )}
      <BudgetOverview spaceId={spaceId} timeZone={timeZone} />
      <Card>
        <h2>{t.recent}</h2>
        <History spaceId={spaceId} timeZone={timeZone} limit={5} />
      </Card>
    </>
  );
}
