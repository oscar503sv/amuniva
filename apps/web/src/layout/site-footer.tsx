import { Icon, SegmentedControl, type SegmentedOption } from "@amuniva/ui";
import type { ReactNode } from "react";
import { useI18n } from "../lib/i18n";
import { rememberPublicLocale } from "../lib/public-locale";
import type { Locale } from "../lib/messages";
import "./site-footer.css";

export function SiteFooter({
  onChange,
  disabled,
  children,
}: {
  onChange?: (locale: Locale) => void;
  disabled?: boolean;
  children?: ReactNode;
}) {
  const { locale, setLocale, t } = useI18n();
  function choosePublicLocale(next: Locale) {
    rememberPublicLocale(next);
    setLocale(next);
  }
  const options: readonly SegmentedOption<Locale>[] = [
    { value: "es", label: t.spanishShort, ariaLabel: t.spanish },
    { value: "en", label: t.englishShort, ariaLabel: t.english },
  ];
  return (
    <footer className="site-footer">
      {children}
      <div className="site-footer__language">
        <span aria-hidden="true">
          <Icon name="globe" />
          {t.language}
        </span>
        <SegmentedControl
          label={t.language}
          value={locale}
          options={options}
          disabled={disabled}
          onChange={onChange ?? choosePublicLocale}
        />
      </div>
    </footer>
  );
}
