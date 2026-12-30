import type { ApiSchemas } from "@amuniva/api-client";
import { Card, Icon, LoadingState } from "@amuniva/ui";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { labels } from "../../lib/catalogs/plans";
import { plusLabels } from "../../lib/catalogs/plus";
import { useI18n } from "../../lib/i18n";
import { moneyStringToMinor } from "../../lib/money";
import { useMoneyFormat } from "../../lib/privacy";
import { plusQuery } from "../../lib/queries/plus";
import { RequestError } from "../../lib/request-error";
import { PlusBenefits, PlusStatus, plusDate } from "../plus-summary";
import { SpacePlan } from "../space-plan";

export function ProfilePlan({
  plan,
  timeZone,
}: {
  plan?: ApiSchemas["SpacePlan"];
  timeZone: string;
}) {
  const { locale, t } = useI18n();
  const copy = plusLabels[locale];
  const { renderMoney } = useMoneyFormat();
  const query = useQuery(plusQuery);
  const data = query.data;
  if (!data)
    return (
      <>
        {plan && <SpacePlan plan={plan} embedded />}
        {query.isError ? (
          <RequestError error={query.error} onRetry={query.refetch} />
        ) : (
          <LoadingState label={t.loading} />
        )}
      </>
    );
  const free = data.plan === "FREE";
  const renew = !!data.notice;
  return (
    <Card className="profile-plan">
      <div className="profile-plan__summary">
        <div>
          <h2>
            <Icon name={renew ? "clock" : "star"} />
            {free ? copy.headline : t.plusPlan}
          </h2>
          {free ? (
            <PlusBenefits />
          ) : (
            <PlusStatus data={data} date={plusDate(locale, timeZone)} />
          )}
        </div>
        {!data.indefinite && (
          <div className="profile-plan__action">
            {free && (
              <p>
                <strong>
                  {renderMoney(moneyStringToMinor(data.monthly), locale)}
                </strong>{" "}
                {copy.perMonth}
              </p>
            )}
            <Link
              to="/app/plus"
              className={
                free || renew
                  ? "ui-button ui-button--primary"
                  : "ui-button ui-button--secondary"
              }
            >
              <span className="ui-button__label">
                {free
                  ? copy.explore
                  : renew
                    ? copy.renew
                    : data.paid
                      ? copy.view
                      : copy.see}
                <Icon name="arrow" />
              </span>
            </Link>
          </div>
        )}
      </div>
      {plan && plan.name === data.plan && (
        <div className="profile-plan__usage">
          {free && (
            <strong>
              {copy.current} · {labels[locale].FREE}
            </strong>
          )}
          <SpacePlan plan={plan} embedded />
        </div>
      )}
    </Card>
  );
}
