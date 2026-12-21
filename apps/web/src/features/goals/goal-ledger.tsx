import { Button, Card, Icon } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useMoneyFormat } from "../../lib/privacy";
import { useI18n } from "../../lib/i18n";
import { useAccounts } from "../../lib/queries/accounts";
import { useGoalContributions, type Goal } from "../../lib/queries/goals";
import { moneyStringToMinor } from "../../lib/money";
import { formatCivilDate } from "../../lib/obligation-dates";
import { StatusLabel } from "../../layout/finance-summary";
import { AccountMark } from "../accounts";
import { QueryState } from "../finance";

function GoalEarmarks({
  goal,
  accounts,
}: {
  goal: Goal;
  accounts: ReturnType<typeof useAccounts>["data"];
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  return (
    <Card className="goal-card">
      <h3>
        <Icon name="wallet" />
        {t.goalEarmarkAccounts}
      </h3>
      <ul className="goal-history">
        {goal.earmarks.map((earmark) => {
          const account = accounts?.find((a) => a.id === earmark.accountId);
          return (
            <li key={earmark.accountId}>
              <Link
                to="/app/accounts/$accountId"
                params={{ accountId: earmark.accountId }}
              >
                {account && <AccountMark account={account} />}{" "}
                {earmark.accountName}
              </Link>
              <span>
                {renderMoney(
                  moneyStringToMinor(earmark.amount, goal.currency),
                  locale,
                  goal.currency,
                )}
              </span>
              {earmark.overdrawn && (
                <StatusLabel icon="alert">{t.goalOverdrawn}</StatusLabel>
              )}
            </li>
          );
        })}
      </ul>
    </Card>
  );
}

export function GoalLedger({
  spaceId,
  goal,
  onVoid,
  busy,
}: {
  spaceId: string;
  goal: Goal;
  onVoid: (contributionId: string) => void;
  busy: boolean;
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const query = useGoalContributions(spaceId, goal.id);
  const accounts = useAccounts(spaceId, "ALL");
  const contributions =
    query.data?.pages.flatMap((page) => page.contributions) ?? [];
  return (
    <div
      className="goal-ledger"
      data-split={goal.earmarks.length > 0 || undefined}
    >
      {goal.earmarks.length > 0 && (
        <GoalEarmarks goal={goal} accounts={accounts.data} />
      )}
      <Card className="goal-card">
        <h3>
          <Icon name="activity" />
          {t.goalHistory}
        </h3>
        <QueryState query={query} layout="list" />
        {query.data &&
          (contributions.length ? (
            <ul className="goal-history">
              {contributions.map((row) => (
                <li key={row.id} data-voided={row.voidedAt ? true : undefined}>
                  <div>
                    <strong className="goal-kind" data-kind={row.kind}>
                      <Icon
                        name={
                          row.kind === "CONTRIBUTION"
                            ? "income"
                            : row.kind === "USE"
                              ? "expense"
                              : "transfer"
                        }
                      />
                      {row.kind === "CONTRIBUTION"
                        ? t.goalContribution
                        : row.kind === "USE"
                          ? t.goalUsed
                          : t.goalWithdrawal}
                    </strong>
                    {" · "}
                    <time dateTime={row.contributionDate}>
                      {formatCivilDate(row.contributionDate, locale)}
                    </time>
                    <p>
                      {row.accountId
                        ? (accounts.data?.find(
                            (account) => account.id === row.accountId,
                          )?.name ?? t.account)
                        : t.goalLegacy}
                    </p>
                    {row.note && <p>{row.note}</p>}
                    {row.movementId && (
                      <Link
                        to="/app/activity"
                        search={{ movementId: row.movementId }}
                      >
                        {t.goalUseViewMovement}
                      </Link>
                    )}
                  </div>
                  <span>
                    {renderMoney(
                      moneyStringToMinor(row.amount, goal.currency),
                      locale,
                      goal.currency,
                    )}
                  </span>
                  {row.voidedAt ? (
                    <StatusLabel icon="reverse">{t.goalVoided}</StatusLabel>
                  ) : (
                    row.kind !== "USE" &&
                    (goal.status === "ACTIVE" || row.accountId === null) && (
                      <Button
                        variant="secondary"
                        onClick={() => onVoid(row.id)}
                        disabled={busy}
                      >
                        {t.goalVoid}
                      </Button>
                    )
                  )}
                </li>
              ))}
            </ul>
          ) : (
            <p>{t.goalHistoryEmpty}</p>
          ))}
        {query.hasNextPage && (
          <Button
            variant="secondary"
            onClick={() => void query.fetchNextPage()}
            busy={query.isFetchingNextPage}
          >
            {t.goalLoadMore}
          </Button>
        )}
      </Card>
    </div>
  );
}
