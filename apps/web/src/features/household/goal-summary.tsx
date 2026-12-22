import { Card, Icon } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useI18n } from "../../lib/i18n";
import { householdGoalsCopy } from "../../lib/catalogs/household-goals";
import { moneyStringToMinor } from "../../lib/money";
import { useHomeGoals, type HomeGoal } from "../../lib/queries/household-goals";
import { QueryState } from "../finance";
import { GoalProgressBar } from "../goals";

export function HouseholdProgress({ goal }: { goal: HomeGoal }) {
  const saved = BigInt(moneyStringToMinor(goal.progress));
  const target = BigInt(moneyStringToMinor(goal.target));
  const achieved = saved >= target;
  // Convert only the bounded display percentage for the native progress element.
  const percentage = achieved ? 100 : Number((saved * 100n) / target);
  return (
    <div className="goal-progress__body">
      <GoalProgressBar
        percentage={percentage}
        goal={{ progress: goal.progress, target: goal.target, currency: "USD" }}
      />
    </div>
  );
}

export function HouseholdGoalSummary({ home }: { home: string }) {
  const { t, locale } = useI18n();
  const copy = householdGoalsCopy[locale];
  const goals = useHomeGoals(home);
  const active = goals.data?.filter((g) => g.status === "ACTIVE").slice(0, 2);
  return (
    <Card className="household-settings home-goal-overview">
      <div className="household-row">
        <h3>{t.householdGoals}</h3>
        <Link
          aria-label={copy.all}
          className="ui-button ui-button--quiet"
          to="/app/household/goals"
        >
          <span className="ui-button__label">
            {copy.view}
            <Icon name="arrow" />
          </span>
        </Link>
      </div>
      <QueryState query={goals} layout="summary" />
      {active &&
        (active.length ? (
          <div className="home-goal-summary">
            {active.map((goal) => (
              <section key={goal.id}>
                <h4>{goal.name}</h4>
                <HouseholdProgress goal={goal} />
              </section>
            ))}
          </div>
        ) : (
          <p>{copy.hint}</p>
        ))}
    </Card>
  );
}
