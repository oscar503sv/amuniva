import { Card, EmptyState, Icon } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useI18n } from "../../lib/i18n";
import { useGoals } from "../../lib/queries/goals";
import { QueryState } from "../finance";
import { todayInTimeZone } from "../../lib/effective-date";
import { GoalProgress } from "./goal-progress";
import { featuredGoal } from "./featured-goal";
import "./goals.css";

export function FeaturedGoalOverview({
  hideEmpty,
  spaceId,
  timeZone,
}: {
  hideEmpty: boolean;
  spaceId: string;
  timeZone: string;
}) {
  const { t } = useI18n();
  const query = useGoals(spaceId, "ACTIVE");
  const today = todayInTimeZone(timeZone);
  const goal = query.isSuccess ? featuredGoal(query.data, today) : undefined;
  if (hideEmpty && !goal && !query.isError) return null;
  return (
    <Card className="goal-card goal-overview">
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
          <GoalProgress goal={goal} today={today} ring />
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
