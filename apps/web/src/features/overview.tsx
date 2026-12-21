import { Link } from "@tanstack/react-router";
import { EmptyState, Icon } from "@amuniva/ui";
import { usdMinor } from "../lib/format";
import { useI18n } from "../lib/i18n";
import { useMoneyFormat } from "../lib/privacy";
import { useAccounts } from "../lib/queries/accounts";
import { accountTotal } from "./accounts/account-total";
import { BudgetOverview } from "./budgets/budget-overview";
import { History } from "./activity/activity";
import { FeaturedGoalOverview } from "./goals/featured-goal-overview";
import { PersonalSpace, QueryState } from "./finance";
import { UpcomingPaymentsOverview } from "./obligations/upcoming-overview";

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
  const result = useAccounts(spaceId, "ALL");
  const accounts = result.data?.filter(
    ({ status, includeInOverview }) => status === "ACTIVE" && includeInOverview,
  );
  const totals = (accounts ?? []).reduce(
    (total, account) =>
      account.earmarked != null && account.available != null
        ? {
            earmarked: total.earmarked + usdMinor(account.earmarked),
            available: total.available + usdMinor(account.available),
          }
        : total,
    { earmarked: 0n, available: 0n },
  );
  return (
    <>
      <QueryState query={result} layout="summary" />
      {result.isSuccess && accounts?.length === 0 && (
        <EmptyState
          icon="wallet"
          title={t.overviewNoAccounts}
          action={
            <Link
              className="ui-button ui-button--secondary"
              to="/app/accounts"
              search={{ status: undefined }}
            >
              {t.accounts}
            </Link>
          }
        />
      )}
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
            <dt>{t.goalEarmarked}</dt>
            <dd className="finance-total">
              {renderMoney(totals.earmarked.toString(), locale, currency)}
            </dd>
          </div>
          <div>
            <dt>{t.goalAvailable}</dt>
            <dd className="finance-total">
              {renderMoney(totals.available.toString(), locale, currency)}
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
        <h3>{t.recent}</h3>
        <History
          spaceId={spaceId}
          timeZone={timeZone}
          limit={5}
          showAccountError={false}
          dateHeading="h4"
        />
      </section>
    </>
  );
}
