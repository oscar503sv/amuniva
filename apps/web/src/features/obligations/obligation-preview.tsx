import { useI18n } from "../../lib/i18n";
import { formatCivilDate } from "../../lib/obligation-dates";

export function ObligationPreview({
  titleId,
  preview,
}: {
  titleId: string;
  preview: string[];
}) {
  const { t, locale } = useI18n();
  return (
    <section className="payments-preview" aria-labelledby={titleId}>
      <h3 id={titleId}>{t.obligationsPreview}</h3>
      {preview.length > 0 ? (
        <ul className="payments-preview-list">
          {preview.map((date) => (
            <li key={date}>
              <time dateTime={date}>{formatCivilDate(date, locale)}</time>
            </li>
          ))}
        </ul>
      ) : (
        <p>{t.obligationsPreviewEmpty}</p>
      )}
      <p className="payments-dialog-hint">{t.obligationsPreviewNote}</p>
    </section>
  );
}
