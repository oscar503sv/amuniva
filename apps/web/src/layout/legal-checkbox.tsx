import { Dialog, LoadingState } from "@amuniva/ui";
import { lazy, Suspense, useState, type MouseEvent } from "react";
import type { LegalKind } from "../legal/document";
import { LegalLinks } from "./legal-links";
import { useI18n } from "../lib/i18n";
import { legalVersion } from "../lib/legal";

const openFullPage = {
  es: "Abrir en página completa (se abre en una pestaña nueva)",
  en: "Open full page (opens in a new tab)",
};

const LegalArticle = lazy(() =>
  import("../legal/document").then(
    ({ LegalArticle }) => ({ default: LegalArticle }),
    // Keep the form and full-page link available if the chunk fails to load.
    () => ({ default: LegalLoadError }),
  ),
);

function LegalLoadError() {
  const { t } = useI18n();
  return <p role="alert">{t.pageLoadFailed}</p>;
}

export default function LegalCheckbox({
  disabled,
  invalid,
  onChange,
}: {
  disabled: boolean;
  invalid?: boolean;
  onChange?: () => void;
}) {
  const { t, locale } = useI18n();
  const [kind, setKind] = useState<LegalKind>();
  function read(event: MouseEvent<HTMLAnchorElement>, kind: LegalKind) {
    if (
      event.button !== 0 ||
      event.ctrlKey ||
      event.metaKey ||
      event.shiftKey ||
      event.altKey
    )
      return;
    event.preventDefault();
    event.currentTarget.focus();
    setKind(kind);
  }

  return (
    <div>
      <label className="legal-checkbox">
        <input
          name="acceptedLegalVersion"
          onChange={onChange}
          type="checkbox"
          value={legalVersion}
          required
          disabled={disabled}
          aria-invalid={invalid || undefined}
          aria-describedby={invalid ? "legal-error" : undefined}
        />
        <LegalLinks onRead={read} />
      </label>
      {invalid && (
        <p id="legal-error" role="alert">
          {t.legalRequired}
        </p>
      )}
      {kind && (
        <Dialog
          title={kind === "terms" ? t.terms : t.privacyPolicy}
          closeLabel={t.close}
          focusKey={kind}
          onClose={() => setKind(undefined)}
        >
          <div className="legal-reader">
            <a
              href={`/${kind}?lang=${locale}`}
              target="_blank"
              rel="noopener noreferrer"
            >
              {openFullPage[locale]}
            </a>
            <Suspense
              fallback={<LoadingState layout="form" label={t.loading} />}
            >
              <LegalArticle kind={kind} modal />
            </Suspense>
          </div>
        </Dialog>
      )}
    </div>
  );
}
