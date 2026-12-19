import type { ApiSchemas } from "@amuniva/api-client";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import "./credit-card-visual.css";

export function CreditCardVisual({
  name,
  currency,
  color,
  debt,
  limit,
  statementDay,
  paymentDueDay,
}: {
  name: string;
  currency: string;
  color: ApiSchemas["CardColor"];
  debt: bigint | null;
  limit: bigint | null;
  statementDay: number | null;
  paymentDueDay: number | null;
}) {
  const { t, locale } = useI18n();
  const { hidden, renderMoney } = useMoneyFormat();
  const money = (minor: bigint | null) =>
    minor === null ? "—" : renderMoney(minor.toString(), locale, currency);
  const available = limit !== null && debt !== null ? limit - debt : null;
  const used =
    limit !== null && limit > 0n && debt !== null
      ? (100n * debt) / limit
      : null;
  const utilization =
    used === null ? null : used < 0n ? 0n : used > 100n ? 100n : used;

  return (
    <div className="credit-card-visual" data-card-color={color}>
      <svg
        className="credit-card-visual__wave"
        viewBox="0 0 180 120"
        fill="none"
        aria-hidden="true"
      >
        <path
          d="M1 105C53 12 87 133 181 23M7 119C61 30 100 145 181 43M24 120C72 58 115 149 181 64"
          stroke="currentColor"
        />
      </svg>
      <div className="credit-card-visual__body">
        <div className="credit-card-visual__identity">
          <p>{t.CREDIT_CARD}</p>
          {name && <strong>{name}</strong>}
        </div>
        <dl className="credit-card-visual__details">
          <div className="credit-card-visual__debt">
            <dt>{t.cardDebt}</dt>
            <dd>{money(debt)}</dd>
          </div>
          {limit === null ? (
            <div className="credit-card-visual__limit">
              <dt>{t.cardLimit}</dt>
              <dd>{t.cardNoLimit}</dd>
            </div>
          ) : (
            <>
              <div>
                <dt>{t.available}</dt>
                <dd>{money(available)}</dd>
              </div>
              <div>
                <dt>{t.cardLimit}</dt>
                <dd>{money(limit)}</dd>
              </div>
            </>
          )}
          {utilization !== null && !hidden && (
            <div className="credit-card-visual__usage">
              <dt className="visually-hidden">{t.cardUsage}</dt>
              <dd>
                <meter
                  className="credit-card-visual__meter"
                  aria-label={t.cardUsage}
                  min={0}
                  max={100}
                  value={Number(utilization)}
                />
              </dd>
            </div>
          )}
          <div>
            <dt>{t.statementDay}</dt>
            <dd>{statementDay ?? "—"}</dd>
          </div>
          <div>
            <dt>{t.dueDay}</dt>
            <dd>{paymentDueDay ?? "—"}</dd>
          </div>
        </dl>
      </div>
    </div>
  );
}
