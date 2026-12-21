import { useI18n } from "../lib/i18n";
import { useSpacePlan } from "../lib/queries/plan";
import { QueryState } from "./finance";
import "./space-plan.css";

import { labels } from "../lib/catalogs/plans";
export function SpacePlan({ spaceId }: { spaceId: string }) {
  const { locale } = useI18n();
  const t = labels[locale];
  const query = useSpacePlan(spaceId);
  if (!query.isSuccess) return <QueryState query={query} layout="list" />;
  const { name, enforced, usage } = query.data;
  const full = usage.some(
    (item) => item.limit !== null && item.used >= item.limit,
  );
  return (
    <div className="space-plan">
      <strong>
        {t.plan} · {t[name]}
      </strong>
      {enforced && (
        <>
          <dl>
            {usage.map(({ resource, used, limit }) => (
              <div key={resource}>
                <dt>{t[resource]}</dt>
                <dd>
                  {used} / {limit ?? t.unlimited}
                  {limit !== null && used >= limit && (
                    <strong> · {t.reached}</strong>
                  )}
                </dd>
              </div>
            ))}
          </dl>
          {full && <p>{t.keep}</p>}
        </>
      )}
    </div>
  );
}
