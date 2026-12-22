import { Button, Card, Icon, Select } from "@amuniva/ui";
import { useState } from "react";
import { useI18n } from "../../lib/i18n";
import { householdGoalsCopy } from "../../lib/catalogs/household-goals";
import { useMoneyFormat } from "../../lib/privacy";
import { moneyStringToMinor } from "../../lib/money";
import {
  useHomeGoals,
  useHomeHistory,
  useMyHomeFunds,
  type HomeGoal,
} from "../../lib/queries/household-goals";
import { SpacePlan } from "../space-plan";
import { useSpacePlan } from "../../lib/queries/plan";
import { PageHeader } from "../../layout/page-header";
import { MemberMark } from "../../layout/member-mark";
import { StatusLabel } from "../../layout/finance-summary";
import { formatPercentage } from "../../lib/format";
import { HouseholdScope, type HouseholdContext } from "../shared-expenses";
import { GoalLandscape } from "../goals";
import { AccountActions, type AccountManagementAction } from "../accounts";
import { HouseholdProgress } from "./goal-summary";
import { contributionsByMember, minor } from "./goal-shares";
import { formatCivilDate } from "../../lib/obligation-dates";
import { todayInTimeZone } from "../../lib/effective-date";
import { QueryState } from "../finance";
import { GoalEditor, type Action } from "./goal-editor";
import "./household-goals.css";

export function HouseholdGoalsPage({ timeZone }: { timeZone: string }) {
  const { t } = useI18n();
  return (
    <div className="goals-page home-goals">
      <PageHeader back="household" actions={null}>
        {t.householdGoals}
      </PageHeader>
      <HouseholdScope>
        {(context) => (
          <GoalList
            context={context}
            key={context.spaceId}
            today={todayInTimeZone(timeZone)}
          />
        )}
      </HouseholdScope>
    </div>
  );
}

function GoalList({
  context,
  today,
}: {
  context: HouseholdContext;
  today: string;
}) {
  const { t, locale } = useI18n();
  const copy = householdGoalsCopy[locale];
  const {
    spaceId: home,
    personalSpaceId: spaceId = "",
    members,
    selfId,
  } = context;
  const goals = useHomeGoals(home);
  const plan = useSpacePlan(home, context.admin ? "ADMIN" : "MEMBER");
  const mine = useMyHomeFunds(spaceId);
  const [action, setAction] = useState<Action>();
  const [paid, setPaid] = useState(false);
  const [archived, setArchived] = useState(false);
  const open = (action: Action) => {
    setPaid(false);
    setAction(action);
  };
  const create = (
    <Button icon="plus" onClick={() => open({ kind: "create" })}>
      {t.goalNew}
    </Button>
  );
  const rows =
    goals.data?.filter(
      (g) => g.status === (archived ? "ARCHIVED" : "ACTIVE"),
    ) ?? [];
  const liveGoal = goals.data?.find((g) => g.id === action?.goal?.id);
  return (
    <>
      {plan && (
        <SpacePlan
          plan={{
            ...plan,
            usage: plan.usage.filter((row) => row.resource === "goals"),
          }}
        />
      )}
      <QueryState query={goals} layout="cards" />
      {spaceId && <QueryState query={mine} layout="list" />}
      {goals.isSuccess && (
        <>
          <div className="home-goals-toolbar">
            <p>{copy.intro}</p>
            {rows.length > 0 && !archived && create}
          </div>
          {goals.data.some((g) => g.status === "ARCHIVED") && (
            <label className="goal-actions">
              {t.goalStatus}
              <Select
                value={archived ? "ARCHIVED" : "ACTIVE"}
                onChange={(e) => setArchived(e.target.value === "ARCHIVED")}
              >
                <option value="ACTIVE">{t.goalActive}</option>
                <option value="ARCHIVED">{t.goalArchived}</option>
              </Select>
            </label>
          )}
          {paid && <p role="status">{copy.recorded}</p>}
          {rows.length === 0 ? (
            <Card className="goal-empty">
              <GoalLandscape />
              <h2>{archived ? t.goalEmpty : copy.empty}</h2>
              <p>{archived ? t.archivedEmptyHint : copy.hint}</p>
              {archived ? (
                <Button variant="secondary" onClick={() => setArchived(false)}>
                  {t.goalActive}
                </Button>
              ) : (
                create
              )}
            </Card>
          ) : (
            <ul className="goal-grid">
              {rows.map((goal) => {
                const own =
                  mine.data?.filter((e) => e.goalId === goal.id) ?? [];
                return (
                  <li key={goal.id}>
                    <GoalCard
                      home={home}
                      goal={goal}
                      me={selfId}
                      today={today}
                      open={open}
                      reversed={own.some((e) => e.reversed)}
                      canWithdraw={own.some((e) => e.reserved !== e.committed)}
                      canFund={Boolean(spaceId)}
                    />
                  </li>
                );
              })}
            </ul>
          )}
        </>
      )}
      {action && (
        <GoalEditor
          action={
            action.kind === "pay" && liveGoal
              ? { ...action, goal: liveGoal }
              : action
          }
          home={home}
          spaceId={spaceId}
          members={members}
          today={today}
          onClose={() => setAction(undefined)}
          onSaved={() => {
            if (action.kind === "pay") setPaid(true);
            if (action.kind === "restore") setArchived(false);
          }}
        />
      )}
    </>
  );
}

function GoalCard({
  home,
  goal,
  me,
  today,
  open,
  reversed,
  canWithdraw,
  canFund,
}: {
  home: string;
  goal: HomeGoal;
  me: string | undefined;
  today: string;
  open: (action: Action) => void;
  reversed: boolean;
  canWithdraw: boolean;
  canFund: boolean;
}) {
  const { t, locale } = useI18n();
  const copy = householdGoalsCopy[locale];
  const { hidden, renderMoney } = useMoneyFormat();
  const money = (value: string) =>
    renderMoney(moneyStringToMinor(value), locale, "USD");
  const people = contributionsByMember(goal);
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set());
  const history = useHomeHistory(home, goal.id, expanded.size > 0);
  const progress = minor(goal.progress);
  const achieved = progress >= minor(goal.target);
  const active = goal.status === "ACTIVE";
  const overdue =
    active && !achieved && goal.targetDate && goal.targetDate < today;
  const management: AccountManagementAction[] = [];
  if (active && canWithdraw)
    management.push({
      id: "withdraw",
      icon: "transfer",
      label: copy.withdraw,
      onSelect: () => open({ kind: "withdraw", goal }),
    });
  if (goal.canEdit && active)
    management.push(
      {
        id: "edit",
        icon: "edit",
        label: t.goalEdit,
        onSelect: () => open({ kind: "edit", goal }),
      },
      {
        id: "archive",
        icon: "archive",
        label: t.goalArchive,
        onSelect: () => open({ kind: "archive", goal }),
      },
    );
  return (
    <Card className="goal-card home-goal">
      <header>
        <div className="goal-card__header">
          <h2>{goal.name}</h2>
          <div
            className="goal-progress__states"
            data-overdue={(!hidden && overdue) || undefined}
            data-achieved={(!hidden && achieved) || undefined}
          >
            {!active ? (
              <StatusLabel icon="archive">{t.goalArchivedStatus}</StatusLabel>
            ) : (
              !hidden &&
              (achieved ? (
                <StatusLabel icon="check">{t.goalAchieved}</StatusLabel>
              ) : overdue ? (
                <StatusLabel icon="alert">{t.goalOverdue}</StatusLabel>
              ) : (
                <StatusLabel icon="clock">{t.goalInProgress}</StatusLabel>
              ))
            )}
          </div>
        </div>
        {goal.targetDate && (
          <p className="goal-target-date">
            <Icon name="calendar" />
            {t.goalTargetDate} ·{" "}
            <time dateTime={goal.targetDate}>
              {formatCivilDate(goal.targetDate, locale)}
            </time>
          </p>
        )}
      </header>
      <HouseholdProgress goal={goal} />
      <dl className="home-goal-stats">
        <div>
          <dt>{copy.free}</dt>
          <dd>{money(goal.spendable)}</dd>
        </div>
        {minor(goal.committed) > 0n && (
          <div>
            <dt>{copy.held}</dt>
            <dd>{money(goal.committed)}</dd>
          </div>
        )}
        {minor(goal.used) > 0n && (
          <div>
            <dt>{t.goalUsed}</dt>
            <dd>{money(goal.used)}</dd>
          </div>
        )}
      </dl>
      {reversed && <p role="status">{copy.reversed}</p>}
      {people.size > 0 ? (
        <section className="home-goal-people">
          <h3>{copy.history}</h3>
          {Array.from(people, ([id, person]) => {
            const name = person.accountDeleted
              ? t.deletedAccount
              : person.name || t.householdUnnamedMember;
            const entries =
              history.data?.pages.flatMap((page) =>
                page.contributions.filter((entry) => entry.userId === id),
              ) ?? [];
            const proportion =
              progress > 0n
                ? (person.total * 1000n + progress / 2n) / progress
                : 0n;
            return (
              <details
                key={id}
                onToggle={(event) => {
                  const open = event.currentTarget.open;
                  setExpanded((current) => {
                    const next = new Set(current);
                    if (open) next.add(id);
                    else next.delete(id);
                    return next;
                  });
                }}
              >
                <summary>
                  <MemberMark name={name} />
                  <span className="home-goal-name">
                    {name}
                    {me === id && <small> · {t.sharedYou}</small>}
                    {person.held > 0n && (
                      <small className="home-goal-pending">
                        <Icon name="clock" />
                        {copy.held}
                      </small>
                    )}
                  </span>
                  <span className="home-goal-share">
                    <strong>
                      {renderMoney(person.total.toString(), locale, "USD")}
                    </strong>
                    {!hidden && progress > 0n && (
                      <small>
                        {formatPercentage(Number(proportion) / 10, locale)}
                      </small>
                    )}
                  </span>
                  <Icon name="chevronDown" />
                </summary>
                {expanded.has(id) && (
                  <>
                    {" "}
                    <QueryState query={history} layout="list" />
                    <ul aria-label={copy.detail}>
                      {entries.map((entry, i) => (
                        <li key={i}>
                          <time dateTime={entry.date}>
                            {formatCivilDate(entry.date, locale)}
                          </time>
                          {(person.deposits > 1 ||
                            entry.amount !== entry.reserved) && (
                            <> · {money(entry.amount)}</>
                          )}
                          {entry.reserved !== entry.amount && (
                            <>
                              {" "}
                              · {copy.remaining} {money(entry.reserved)}
                            </>
                          )}
                          {minor(entry.used) > 0n && (
                            <>
                              {" "}
                              · {t.goalUsed} {money(entry.used)}
                            </>
                          )}
                        </li>
                      ))}
                    </ul>
                    {history.hasNextPage &&
                      entries.length < person.deposits && (
                        <Button
                          variant="quiet"
                          disabled={history.isFetching}
                          onClick={() => void history.fetchNextPage()}
                        >
                          {t.loadMore}
                        </Button>
                      )}
                  </>
                )}
              </details>
            );
          })}
        </section>
      ) : (
        <p>{copy.first}</p>
      )}
      <footer>
        {active && canFund && (
          <div className="goal-actions">
            <Button icon="plus" onClick={() => open({ kind: "add", goal })}>
              {copy.add}
            </Button>
            {minor(goal.spendable) > 0n && (
              <Button
                variant="secondary"
                onClick={() => open({ kind: "pay", goal })}
              >
                {t.goalUseAction}
              </Button>
            )}
          </div>
        )}
        <AccountActions managementActions={management} />
        {!active && goal.canEdit && (
          <Button
            variant="secondary"
            onClick={() => open({ kind: "restore", goal })}
          >
            {t.goalReactivate}
          </Button>
        )}
      </footer>
    </Card>
  );
}
