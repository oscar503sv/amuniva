import { Icon } from "@amuniva/ui";
import { formatPercentage } from "../../lib/format";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import type { Goal } from "../../lib/queries/goals";
import { moneyStringToMinor } from "../movement-form/amount";
import { formatCivilDate } from "../obligations/dates";

export function GoalProgress({ goal, today }: { goal: Goal; today: string }) {
  const { t, locale } = useI18n();
  const { hidden, renderMoney } = useMoneyFormat();
  const [before, afterProgress = ""] = t.goalProgressOf.split("{progress}");
  const [between, after] = afterProgress.split("{target}");
  const percentage = Math.min(100, Math.max(0, Number(goal.percentage) || 0));
  const percentageLabel = formatPercentage(percentage, locale);
  const used = moneyStringToMinor(goal.used, goal.currency);
  const overdue =
    !goal.achieved && goal.targetDate !== null && goal.targetDate < today;
  return (
    <div className="goal-progress">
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
          {!hidden && (
            <span className="goal-progress__percentage">{percentageLabel}</span>
          )}
          {goal.achieved && (
            <span className="goal-achieved">{t.goalAchieved}</span>
          )}
        </div>
      </div>
      {!hidden && (
        <progress
          className="goal-progress__bar"
          aria-label={t.goalProgress}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={percentage}
          aria-valuetext={percentageLabel}
          value={percentage}
          max={100}
        />
      )}
      {BigInt(used) > 0n && (
        <p>
          {t.goalUsed} · {renderMoney(used, locale, goal.currency)}
        </p>
      )}
      {goal.targetDate && (
        <p
          className={`goal-target-date${overdue ? " goal-target-date--overdue" : ""}`}
        >
          <Icon name="calendar" />
          <span>
            {t.goalTargetDate}
            {" · "}
            <time dateTime={goal.targetDate}>
              {formatCivilDate(goal.targetDate, locale)}
            </time>
          </span>
          {overdue && (
            <>
              <span aria-hidden="true">·</span>
              <span className="goal-overdue">{t.goalOverdue}</span>
            </>
          )}
        </p>
      )}
    </div>
  );
}
