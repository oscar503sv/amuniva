import type { MouseEvent } from "react";
import type { LegalKind } from "../legal/document";
import { useI18n } from "../lib/i18n";

export function LegalLinks({
  onRead,
}: {
  onRead?: (event: MouseEvent<HTMLAnchorElement>, kind: LegalKind) => void;
}) {
  const { t, locale } = useI18n();
  function link(kind: LegalKind, label: string) {
    return (
      <a
        href={`/${kind}?lang=${locale}`}
        target="_blank"
        rel="noopener noreferrer"
        aria-haspopup={onRead ? "dialog" : undefined}
        onClick={onRead && ((event) => onRead(event, kind))}
      >
        {label}
      </a>
    );
  }
  return (
    <span className="legal-links">
      {onRead && t.acceptPrefix}
      {link("terms", t.terms)}
      {onRead ? t.acceptJoin : " · "}
      {link("privacy", t.privacyPolicy)}
    </span>
  );
}
