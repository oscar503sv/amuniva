import { useI18n } from "../lib/i18n";

export function Brand() {
  const { t } = useI18n();
  return (
    <span className="brand">
      <span className="brand-mark" aria-hidden="true" />
      {t.brand}
    </span>
  );
}
