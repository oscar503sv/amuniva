import { Icon } from "@amuniva/ui";
import { formatPercentage } from "../../lib/format";
import { useI18n } from "../../lib/i18n";
import { moneyStringToMinor, type MinorUnits } from "../../lib/money";
import { useMoneyFormat } from "../../lib/privacy";

export const priority = { over: 0, at: 1, near: 2, normal: 3 };

export function budgetUsage(spent: string, limit: string, currency: string) {
  const used: MinorUnits = BigInt(moneyStringToMinor(spent, currency));
  const cap: MinorUnits = BigInt(moneyStringToMinor(limit, currency));
  const status: keyof typeof priority =
    used > cap
      ? "over"
      : used === cap
        ? "at"
        : used * 5n >= cap * 4n
          ? "near"
          : "normal";
  // Refunds can make net spending negative. Only the graphic is clamped.
  const percent =
    used <= 0n ? 0 : used >= cap ? 100 : Number((used * 100n) / cap);
  return { used, cap, status, percent };
}

type Usage = ReturnType<typeof budgetUsage>;

export function BudgetProgress({
  label,
  usage,
  currency,
  ring = false,
}: {
  label: string;
  usage: Usage;
  currency: string;
  ring?: boolean;
}) {
  const { t, locale } = useI18n();
  const { moneyText, hidden } = useMoneyFormat();
  const { used, cap, status, percent } = usage;
  const statusText = {
    over: t.budgetOverspent,
    at: t.budgetAtLimit,
    near: t.budgetNearLimit,
    normal: t.budgetNormal,
  }[status];
  const description = t.budgetProgress
    .replace("{spent}", moneyText(used.toString(), locale, currency))
    .replace("{limit}", moneyText(cap.toString(), locale, currency))
    .replace("{status}", statusText);
  const tiny = percent === 0 && used > 0n;

  const badge = (
    <span className="budget-status">
      <Icon name={status === "normal" ? "check" : "alert"} />
      {statusText}
    </span>
  );
  return (
    <div
      className={ring ? "budget-ring" : "budget-progress"}
      data-status={status}
    >
      {ring ? (
        <div className="budget-dial" aria-hidden="true">
          <svg viewBox="0 0 120 120" fill="none" strokeWidth="10">
            <circle cx="60" cy="60" r="53" className="budget-dial__track" />
            {percent > 0 && (
              <circle
                cx="60"
                cy="60"
                r="53"
                pathLength="100"
                strokeDasharray={`${percent} 100`}
                transform="rotate(-90 60 60)"
              />
            )}
          </svg>
          {hidden || used < 0n ? (
            <Icon name={hidden ? "eyeOff" : "reverse"} />
          ) : (
            <strong>
              {status === "over" ? ">" : tiny ? "<" : ""}
              {formatPercentage(tiny ? 1 : percent, locale)}
            </strong>
          )}
        </div>
      ) : null}
      {badge}
      <progress
        className={ring ? "visually-hidden" : "budget-bar"}
        max={100}
        value={percent}
        aria-label={label}
        aria-valuetext={description}
      />
    </div>
  );
}
