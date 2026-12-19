import { useMoneyFormat } from "../../lib/privacy";
import { useI18n } from "../../lib/i18n";
import type { ObligationOccurrence } from "../../lib/queries/obligations";
import { moneyStringToMinor } from "../movement-form/amount";

type MoneyOccurrence = Pick<
  ObligationOccurrence,
  "currency" | "expectedAmount" | "cardInstallmentsDue"
>;

export function CardInstallmentsDueNote({
  occurrence,
}: {
  occurrence: MoneyOccurrence;
}) {
  const { t, locale } = useI18n();
  const { hidden, renderMoney } = useMoneyFormat();
  if (occurrence.cardInstallmentsDue == null) return null;
  const dueMinor = BigInt(
    moneyStringToMinor(occurrence.cardInstallmentsDue, occurrence.currency),
  );
  if (dueMinor <= 0n) return null;
  const expectedMinor = BigInt(
    moneyStringToMinor(occurrence.expectedAmount, occurrence.currency),
  );
  const [before = "", after = ""] =
    t.paymentsCardInstallmentsDue.split("{amount}");
  return (
    <div className="payments-card-installments">
      <span>
        {before}
        <strong className="finance-money">
          {renderMoney(
            moneyStringToMinor(
              occurrence.cardInstallmentsDue,
              occurrence.currency,
            ),
            locale,
            occurrence.currency,
          )}
        </strong>
        {after}
      </span>
      {!hidden && expectedMinor < dueMinor && (
        <span className="payments-card-warning" role="note">
          {t.paymentsCardInstallmentsExceed}
        </span>
      )}
    </div>
  );
}
