import { Icon } from "@amuniva/ui";
import { useI18n } from "../lib/i18n";
import { useMoneyFormat } from "../lib/privacy";
import { useAccounts } from "../lib/queries/accounts";
import { accountTotal } from "./accounts/accounts";
import { BudgetOverview } from "./budgets/budgets";
import { History } from "./activity/activity";
import { FeaturedGoalOverview } from "./goals/featured-goal-overview";
import { PersonalSpace, QueryState } from "./finance";
import { UpcomingPaymentsOverview } from "./obligations/payments-page";

export function Overview({
  timeZone,
  remindersEnabled,
}: {
  timeZone: string;
  remindersEnabled: boolean;
}) {
  return (
    <PersonalSpace>
      {(spaceId, currency) => (
        <OverviewContent
          spaceId={spaceId}
          currency={currency}
          timeZone={timeZone}
          remindersEnabled={remindersEnabled}
        />
      )}
    </PersonalSpace>
  );
}

function OverviewContent({
  spaceId,
  currency,
  timeZone,
  remindersEnabled,
}: {
  spaceId: string;
  currency: string;
  timeZone: string;
  remindersEnabled: boolean;
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const result = useAccounts(spaceId);
  const accounts = result.data?.filter(
    ({ includeInOverview }) => includeInOverview,
  );
  return (
    <>
      <QueryState query={result} />
      {accounts?.length === 0 && <p>{t.overviewNoAccounts}</p>}
      {!!accounts?.length && (
        <dl className="overview-totals">
          <div>
            <dt>
              <Icon name="wallet" />
              {t.overviewAssets}
            </dt>
            <dd className="finance-total">
              {renderMoney(
                accountTotal(accounts, "ASSET").toString(),
                locale,
                currency,
              )}
            </dd>
          </div>
          <div>
            <dt>
              <Icon name="card" />
              {t.overviewDebts}
            </dt>
            <dd className="finance-total">
              {renderMoney(
                accountTotal(accounts, "LIABILITY").toString(),
                locale,
                currency,
              )}
            </dd>
          </div>
        </dl>
      )}
      <BudgetOverview spaceId={spaceId} timeZone={timeZone} />
      <UpcomingPaymentsOverview
        spaceId={spaceId}
        timeZone={timeZone}
        currency={currency}
        remindersEnabled={remindersEnabled}
      />
      <FeaturedGoalOverview spaceId={spaceId} timeZone={timeZone} />
      <section className="overview-history">
        <h2>{t.recent}</h2>
        <History spaceId={spaceId} timeZone={timeZone} limit={5} />
      </section>
    </>
  );
}
