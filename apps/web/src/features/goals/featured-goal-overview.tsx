import { Card, EmptyState, Icon } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useI18n } from "../../lib/i18n";
import { useGoals, type Goal } from "../../lib/queries/goals";
import { QueryState } from "../finance";
import { todayInTimeZone } from "../../lib/effective-date";
import { GoalProgress } from "./goal-progress";
import "./goals.css";

function featuredGoal(goals: Goal[], today: string): Goal | undefined {
  const active = goals.filter(({ status }) => status === "ACTIVE");
  const pinned = active.find(({ featured }) => featured);
  if (pinned) return pinned;

  const dated = active
    .flatMap((goal) =>
      !goal.achieved && goal.targetDate
        ? [{ goal, date: goal.targetDate }]
        : [],
    )
    .sort((a, b) => a.date.localeCompare(b.date));
  return (
    dated.find(({ date }) => date >= today)?.goal ??
    dated.at(-1)?.goal ??
    active.sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt))[0]
  );
}

export function FeaturedGoalOverview({
  spaceId,
  timeZone,
}: {
  spaceId: string;
  timeZone: string;
}) {
  const { t } = useI18n();
  const query = useGoals(spaceId, "ACTIVE");
  const today = todayInTimeZone(timeZone);
  const goal = query.isSuccess ? featuredGoal(query.data, today) : undefined;
  return (
    <Card className="goal-card">
      <h3>{t.goalFeatured}</h3>
      <QueryState query={query} layout="card" />
      {goal ? (
        <>
          <div className="goal-card__header">
            <h4>
              <Link to="/app/goals/$goalId" params={{ goalId: goal.id }}>
                {goal.name}
              </Link>
            </h4>
            {goal.featured && (
              <span className="goal-feature-indicator" aria-hidden="true">
                <Icon name="star" />
              </span>
            )}
          </div>
          <p>{t.goalDeclaredProgress}</p>
          <GoalProgress goal={goal} today={today} />
        </>
      ) : query.isSuccess ? (
        <EmptyState
          icon="check"
          title={t.goalEmpty}
          description={t.goalEmptyHint}
          action={
            <Link
              className="ui-button ui-button--primary"
              to="/app/goals"
              search={{ create: true }}
            >
              {t.goalCreateFromOverview}
            </Link>
          }
        />
      ) : null}
    </Card>
  );
}
