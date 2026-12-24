import { Link } from "@tanstack/react-router";
import { lazy, Suspense, useState } from "react";
import { Card, EmptyState, Icon, LoadingState } from "@amuniva/ui";
import { chunkFailure } from "../lib/lazy-page";
import { usdMinor } from "../lib/format";
import { useI18n } from "../lib/i18n";
import { useMoneyFormat } from "../lib/privacy";
import { useAccounts } from "../lib/queries/accounts";
import { useHouseholdSpace } from "../lib/queries/spaces";
import { useFirstSteps } from "../lib/queries/first-steps";
import { hideFirstSteps } from "../lib/first-steps-preference";
import { accountTotal, AccountLink } from "./accounts";
import { BudgetOverview } from "./budgets";
import { FeaturedGoalOverview } from "./goals";
import { PersonalSpace, QueryState } from "./finance";
import { UpcomingPaymentsOverview } from "./obligations";

const History = lazy(async () => ({
  default: (await import("./activity").catch(chunkFailure)).History,
}));
const FirstSteps = lazy(() => import("./first-steps").catch(chunkFailure));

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
          key={spaceId}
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
  const household = useHouseholdSpace();
  const [dismissed, setDismissed] = useState(false);
  const progress = useFirstSteps(
    spaceId,
    timeZone,
    !dismissed && !result.isError,
  );
  const loading = <LoadingState layout="summary" label={t.loading} />;
  const waiting =
    !dismissed &&
    !result.isError &&
    (result.isPending ||
      progress.isPending ||
      (result.isFetching && !result.isFetchedAfterMount) ||
      (household.isFetching && !household.isFetchedAfterMount));
  const steps =
    !waiting &&
    !dismissed &&
    result.isSuccess &&
    household.isSuccess &&
    progress.isSuccess &&
    progress.data &&
    (!result.data.length ||
      !progress.data.movement ||
      !progress.data.budget.any)
      ? progress.data
      : null;
  const compact = !result.data?.length && (waiting || !!steps);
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
  // Keep the API order, reserving one of the three shortcuts for a card.
  const card = accounts?.find((account) => account.type === "CREDIT_CARD");
  const shortcuts = accounts?.slice(0, 3) ?? [];
  if (card && !shortcuts.includes(card)) shortcuts[2] = card;
  const money = (minor: bigint) =>
    renderMoney(minor.toString(), locale, currency);
  return (
    <div
      className="overview-grid"
      data-first-steps={(!!steps && !result.data?.length) || undefined}
    >
      <QueryState query={result} layout="summary" />
      {compact && waiting && !result.isPending && loading}
      {steps && result.data && (
        <Suspense fallback={loading}>
          <FirstSteps
            accounts={result.data}
            movement={steps.movement}
            budget={steps.budget.any}
            household={!!household.data}
            onHide={() => {
              hideFirstSteps(steps.key);
              setDismissed(true);
              document.querySelector<HTMLElement>(".page-header h1")?.focus();
            }}
          />
        </Suspense>
      )}
      {!compact && result.isSuccess && accounts?.length === 0 && (
        <Card className="overview-empty">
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
        </Card>
      )}
      {!!accounts?.length && (
        <>
          <Card className="overview-totals">
            <div className="summary-hero">
              <dl>
                <dt>{t.goalAvailable}</dt>
                <dd className="summary-amount">{money(totals.available)}</dd>
              </dl>
              <p>{t.overviewAvailableHint}</p>
              <Hills />
            </div>
            <dl className="summary-metrics">
              <div>
                <dt>
                  <Icon name="wallet" />
                  {t.overviewAssets}
                </dt>
                <dd>{money(accountTotal(accounts, "ASSET"))}</dd>
              </div>
              <div>
                <dt>
                  <Icon name="star" />
                  {t.goalEarmarked}
                </dt>
                <dd>{money(totals.earmarked)}</dd>
              </div>
              <div>
                <dt>
                  <Icon name="card" />
                  {t.overviewDebts}
                </dt>
                <dd>{money(accountTotal(accounts, "LIABILITY"))}</dd>
              </div>
            </dl>
          </Card>
          <Card className="overview-wallet">
            <div className="overview-heading">
              <h3>{t.accounts}</h3>
              <Link
                className="budget-link"
                to="/app/accounts"
                search={{ status: undefined }}
              >
                {t.viewAccounts}
                <Icon name="arrow" />
              </Link>
            </div>
            <ul className="ui-list" aria-label={t.accounts}>
              {shortcuts.map((account) => (
                <li key={account.id}>
                  <AccountLink account={account} preview />
                </li>
              ))}
            </ul>
          </Card>
        </>
      )}
      {(!compact || steps?.budget.current) && (
        <Card>
          <BudgetOverview spaceId={spaceId} timeZone={timeZone} />
        </Card>
      )}
      <UpcomingPaymentsOverview
        hideEmpty={compact}
        accounts={accounts ?? []}
        spaceId={spaceId}
        timeZone={timeZone}
        currency={currency}
        remindersEnabled={remindersEnabled}
      />
      {!compact && (
        <Card className="overview-history">
          <h3>{t.recent}</h3>
          <Suspense fallback={loading}>
            <History
              spaceId={spaceId}
              timeZone={timeZone}
              limit={5}
              overview
              dateHeading="h4"
            />
          </Suspense>
        </Card>
      )}
      <FeaturedGoalOverview
        hideEmpty={compact}
        spaceId={spaceId}
        timeZone={timeZone}
      />
    </div>
  );
}

function Hills() {
  return (
    <svg className="overview-hills" viewBox="0 0 300 180" aria-hidden="true">
      <circle cx="214" cy="80" r="45" fill="var(--color-peach)" />
      <path
        d="M135 53q10-4 17 5 6-13 18-11m-50-16q7-2 12 4 3-8 11-8"
        fill="none"
        stroke="var(--color-surface)"
        strokeWidth="2"
        strokeLinecap="round"
      />
      <path d="M20 180Q90 90 174 101T300 70V180Z" fill="var(--color-sage)" />
      <path d="M0 180Q80 130 152 137T300 107V180Z" fill="var(--color-ink)" />
      <path
        d="M118 180Q238 152 196 139T215 109Q191 122 207 133T176 180Z"
        fill="var(--color-ivory)"
      />
      <path
        d="M240 147q-12-23 3-75 16 51 4 75zm23-5q-8-17 3-46 10 31 3 46z"
        fill="var(--color-ink)"
      />
    </svg>
  );
}
