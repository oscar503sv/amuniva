import "./plus-summary.css";
import type { ApiSchemas } from "@amuniva/api-client";
import { Icon } from "@amuniva/ui";
import { plusLabels } from "../lib/catalogs/plus";
import { useI18n } from "../lib/i18n";
import type { Locale } from "../lib/messages";

export type PlusSummary = ApiSchemas["PlusSummary"];

export function plusDate(locale: Locale, timeZone: string) {
  const formatter = new Intl.DateTimeFormat(locale, {
    dateStyle: "medium",
    timeStyle: "short",
    timeZone,
    hourCycle: "h23",
  });
  return (text: string) => formatter.format(new Date(text));
}

export function PlusStatus({
  data,
  date,
}: {
  data: PlusSummary;
  date: (text: string) => string;
}) {
  const { locale } = useI18n();
  const copy = plusLabels[locale];
  return (
    <>
      {!data.indefinite && data.notice && <strong>{copy[data.notice]}</strong>}
      {data.notice === "GRACE" && data.grace ? (
        <p>
          {copy.grace} {date(data.grace)}
        </p>
      ) : (
        data.paid && (
          <p>
            {copy.expiry} {date(data.paid)}
          </p>
        )
      )}
      {data.indefinite && <p>{copy.unlimited}</p>}
      {data.gift && (
        <p>
          {copy.gift} {date(data.gift)}
        </p>
      )}
    </>
  );
}

export function PlusBenefits({
  personalOnly = false,
}: {
  personalOnly?: boolean;
}) {
  const { locale } = useI18n();
  const icons = ["wallet", "calendar", "star", "household"] as const;
  return (
    <ul className="plus-benefits">
      {plusLabels[locale].benefits
        .slice(0, personalOnly ? 3 : 4)
        .map((text, i) => (
          <li key={text}>
            <Icon name={icons[i]!} />
            {text}
          </li>
        ))}
    </ul>
  );
}
