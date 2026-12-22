import { Icon } from "@amuniva/ui";
import { SummaryDial, StatusLabel } from "../../layout/finance-summary";
import { formatPercentage } from "../../lib/format";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import type { Goal } from "../../lib/queries/goals";
import { moneyStringToMinor } from "../../lib/money";
import { formatCivilDate } from "../../lib/obligation-dates";

export function GoalProgress({
  goal,
  today,
  ring = false,
}: {
  goal: Goal;
  today: string;
  ring?: boolean;
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  // The API rounds to two decimals, so an unfinished goal can already say 100.00.
  const ratio = Number(goal.percentage);
  const percentage = goal.achieved
    ? 100
    : Number.isFinite(ratio)
      ? Math.min(99, Math.max(0, Math.floor(ratio)))
      : 0;
  const percentageLabel = formatPercentage(percentage, locale);
  const used = moneyStringToMinor(goal.used, goal.currency);
  const overdue =
    goal.status === "ACTIVE" &&
    !goal.achieved &&
    goal.targetDate !== null &&
    goal.targetDate < today;
  return (
    <div className="goal-progress" data-ring={ring || undefined}>
      {ring && (
        <SummaryDial percent={percentage}>
          <strong>{percentageLabel}</strong>
        </SummaryDial>
      )}
      <div className="goal-progress__body">
        <GoalProgressBar goal={goal} percentage={percentage} ring={ring} />
        {BigInt(used) > 0n && (
          <p>
            {t.goalUsed} · {renderMoney(used, locale, goal.currency)}
          </p>
        )}
        <div
          className="goal-progress__states"
          data-overdue={overdue || undefined}
          data-achieved={goal.achieved || undefined}
        >
          {goal.status === "ARCHIVED" && (
            <StatusLabel icon="archive">{t.goalArchivedStatus}</StatusLabel>
          )}
          {goal.achieved && (
            <StatusLabel icon="check">{t.goalAchieved}</StatusLabel>
          )}
          {overdue && <StatusLabel icon="alert">{t.goalOverdue}</StatusLabel>}
          {!overdue && !goal.achieved && goal.status === "ACTIVE" && (
            <StatusLabel icon="clock">{t.goalInProgress}</StatusLabel>
          )}
        </div>
        {goal.targetDate && (
          <p className="goal-target-date">
            <Icon name="calendar" />
            <span>
              {t.goalTargetDate}
              {" · "}
              <time dateTime={goal.targetDate}>
                {formatCivilDate(goal.targetDate, locale)}
              </time>
            </span>
          </p>
        )}
      </div>
    </div>
  );
}

export function GoalProgressBar({
  goal,
  percentage,
  ring = false,
}: {
  goal: Pick<Goal, "progress" | "target" | "currency">;
  percentage: number;
  ring?: boolean;
}) {
  const { t, locale } = useI18n();
  const { hidden, renderMoney } = useMoneyFormat();
  const percentageLabel = formatPercentage(percentage, locale);
  const [before, afterProgress = ""] = t.goalProgressOf.split("{progress}");
  const [between, after] = afterProgress.split("{target}");
  return (
    <>
      <div className="goal-progress__summary">
        <p className="goal-progress__amounts">
          <strong className="goal-progress__current">
            {before}
            {renderMoney(
              moneyStringToMinor(goal.progress, goal.currency),
              locale,
              goal.currency,
            )}
          </strong>
          <span className="goal-progress__target">
            {between}
            {renderMoney(
              moneyStringToMinor(goal.target, goal.currency),
              locale,
              goal.currency,
            )}
            {after}
          </span>
        </p>
        <div className="goal-progress__meta">
          {!hidden && !ring && (
            <span className="goal-progress__percentage">{percentageLabel}</span>
          )}
        </div>
      </div>
      {!hidden && (
        <progress
          className={ring ? "visually-hidden" : "goal-progress__bar"}
          aria-label={t.goalProgress}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={percentage}
          aria-valuetext={percentageLabel}
          value={percentage}
          max={100}
        />
      )}
    </>
  );
}
