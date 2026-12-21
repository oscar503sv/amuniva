import { Card, EmptyState } from "@amuniva/ui";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import { useSharedExpenseContributions } from "../../lib/queries/shared-expenses";
import { QueryState } from "../finance";

// Paid, allocated and net stay as three separate amounts (AMU-064). Only
// member names and household aggregates appear: no accounts or balances.
export function Contributions({
  spaceId,
  summary = false,
}: {
  spaceId: string;
  summary?: boolean;
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const query = useSharedExpenseContributions(spaceId);
  return (
    <section className="shared-section" aria-labelledby="shared-contrib-title">
      <h2 id="shared-contrib-title">
        {summary ? t.balanceSummary : t.sharedContributions}
      </h2>
      <p className="shared-hint">
        {summary ? t.balanceSummaryHint : t.sharedContributionsHint}
      </p>
      <QueryState query={query} layout="list" />
      {query.isSuccess &&
        (query.data.length === 0 ? (
          <EmptyState icon="household" title={t.sharedContributionsEmpty} />
        ) : (
          <ul className="shared-contributions">
            {query.data.map((row) => (
              <li key={row.userId}>
                <Card className="shared-contribution">
                  <h3>{row.displayName ?? t.householdUnnamedMember}</h3>
                  <dl>
                    <div>
                      <dt>{t.sharedPaid}</dt>
                      <dd>{renderMoney(row.paidMinor, locale)}</dd>
                    </div>
                    <div>
                      <dt>{t.sharedAllocated}</dt>
                      <dd>{renderMoney(row.allocatedMinor, locale)}</dd>
                    </div>
                    <div>
                      <dt>{t.sharedNet}</dt>
                      <dd
                        className={
                          row.netMinor.startsWith("-")
                            ? "shared-net shared-net--negative"
                            : "shared-net"
                        }
                      >
                        {renderMoney(
                          row.netMinor,
                          locale,
                          "USD",
                          BigInt(row.netMinor) !== 0n,
                        )}
                      </dd>
                    </div>
                  </dl>
                </Card>
              </li>
            ))}
          </ul>
        ))}
    </section>
  );
}
