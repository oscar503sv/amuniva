import { Icon } from "@amuniva/ui";
import { useI18n } from "../lib/i18n";
import "./private-movement-notice.css";

// Every movement is recorded in the personal space (ADR-021), whichever
// context the person was in when they opened the form or dialog.
export function PrivateMovementNotice({
  badgeOnly = false,
}: { badgeOnly?: boolean } = {}) {
  const { t } = useI18n();
  return (
    <div className="private-notice">
      <span className="private-notice__badge">
        <Icon name="lock" />
        {t.movementSpaceBadge}
      </span>
      {!badgeOnly && (
        <span className="private-notice__text">{t.movementSpacePrivacy}</span>
      )}
    </div>
  );
}
