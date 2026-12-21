import { StatusLabel, SummaryDial } from "../../layout/finance-summary";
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

  return (
    <div
      className={ring ? "budget-ring" : "budget-progress"}
      data-status={hidden ? undefined : status}
    >
      {ring ? (
        <SummaryDial percent={percent}>
          {used < 0n ? (
            <Icon name="reverse" />
          ) : (
            <strong>
              {status === "over" ? ">" : tiny ? "<" : ""}
              {formatPercentage(tiny ? 1 : percent, locale)}
            </strong>
          )}
        </SummaryDial>
      ) : null}
      {!hidden && (
        <>
          <StatusLabel icon={status === "normal" ? "check" : "alert"}>
            {statusText}
          </StatusLabel>
          <progress
            className={ring ? "visually-hidden" : "budget-bar"}
            max={100}
            value={percent}
            aria-label={label}
            aria-valuetext={description}
          />
        </>
      )}
    </div>
  );
}
