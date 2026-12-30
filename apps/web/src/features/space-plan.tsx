import { PlusLink } from "../lib/plus-link";
import type { ApiSchemas } from "@amuniva/api-client";
import { labels } from "../lib/catalogs/plans";
import { useI18n } from "../lib/i18n";
import "./space-plan.css";

export function SpacePlan({
  plan,
  includeInvitations = false,
  embedded = false,
}: {
  plan: ApiSchemas["SpacePlan"];
  includeInvitations?: boolean;
  embedded?: boolean;
}) {
  const { locale } = useI18n();
  const t = labels[locale];
  const { name, usage } = plan;
  const full = usage.some(
    (item) => item.limit !== null && item.used >= item.limit,
  );
  return (
    <div className="space-plan">
      {!embedded && (
        <strong>
          {t.plan} · {t[name]}
        </strong>
      )}
      <dl>
        {usage.map(({ resource, used, limit }) => (
          <div key={resource}>
            <dt>
              {resource === "members" && includeInvitations
                ? t.membersAndInvitations
                : t[resource]}
            </dt>
            <dd>
              {used} / {limit ?? t.unlimited}
              {limit !== null && used >= limit && (
                <strong> · {t.reached}</strong>
              )}
            </dd>
          </div>
        ))}
      </dl>
      {full && (
        <p>
          {t.keep} {!embedded && <PlusLink />}
        </p>
      )}
    </div>
  );
}
