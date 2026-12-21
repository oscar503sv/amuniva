import { useI18n } from "../lib/i18n";
import { legalVersion } from "../lib/legal";

export function LegalLinks({ accept = false }: { accept?: boolean }) {
  const { t, locale } = useI18n();
  return (
    <span className="legal-links">
      {accept && t.acceptPrefix}
      <a
        href={"/terms?lang=" + locale}
        target="_blank"
        rel="noopener noreferrer"
      >
        {t.terms}
      </a>
      {accept ? t.acceptJoin : " · "}
      <a
        href={"/privacy?lang=" + locale}
        target="_blank"
        rel="noopener noreferrer"
      >
        {t.privacyPolicy}
      </a>
    </span>
  );
}

export function LegalCheckbox({
  disabled,
  invalid,
  onChange,
}: {
  disabled: boolean;
  invalid?: boolean;
  onChange?: () => void;
}) {
  const { t } = useI18n();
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
        <LegalLinks accept />
      </label>
      {invalid && (
        <p id="legal-error" role="alert">
          {t.legalRequired}
        </p>
      )}
    </div>
  );
}
