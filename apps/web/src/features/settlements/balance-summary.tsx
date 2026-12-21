import { Icon } from "@amuniva/ui";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import type { Position } from "../../lib/queries/settlements";

export function BalanceSummary({
  pairs,
}: {
  pairs: readonly { position?: Position }[];
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  // A credit with one person never offsets a debt with another.
  let owing = 0n;
  let due = 0n;
  for (const { position } of pairs) {
    const net = BigInt(position?.netMinor ?? "0");
    if (net < 0n) owing -= net;
    else due += net;
  }
  return (
    <div className="shared-panel shared-section">
      <dl className="shared-totals">
        <div>
          <dt>
            <Icon name="expense" />
            {t.balanceOwingTotal}
          </dt>
          <dd>{renderMoney(owing.toString(), locale)}</dd>
        </div>
        <div>
          <dt>
            <Icon name="income" />
            {t.balanceDueTotal}
          </dt>
          <dd>{renderMoney(due.toString(), locale)}</dd>
        </div>
      </dl>
      <p className="shared-hint">{t.balancePairsHint}</p>
    </div>
  );
}
