import { Icon } from "@amuniva/ui";
import { useEffect, useState } from "react";
import { useI18n } from "../lib/i18n";
import { usePrivacy } from "../lib/privacy";

export function PrivacyToggle() {
  const { t } = useI18n();
  const { hidden, toggle } = usePrivacy();
  const [hover, setHover] = useState(false);
  const [focus, setFocus] = useState(false);
  const [dismissed, setDismissed] = useState(false);
  const showHint = (hover || focus) && !dismissed;
  const label = hidden ? t.showAmounts : t.hideAmounts;

  useEffect(() => {
    if (!showHint) return;
    function dismiss(event: KeyboardEvent) {
      if (event.key === "Escape") setDismissed(true);
    }
    document.addEventListener("keydown", dismiss);
    return () => document.removeEventListener("keydown", dismiss);
  }, [showHint]);

  return (
    <span
      className="privacy-toggle"
      onPointerEnter={(event) => {
        if (event.pointerType === "touch") return;
        setHover(true);
        setDismissed(false);
      }}
      onPointerLeave={() => setHover(false)}
    >
      <button
        type="button"
        className="ui-button ui-button--quiet privacy-toggle__button"
        aria-label={label}
        aria-pressed={hidden}
        onFocus={(event) => {
          setFocus(event.currentTarget.matches(":focus-visible"));
          setDismissed(false);
        }}
        onBlur={() => setFocus(false)}
        onClick={toggle}
      >
        <Icon name={hidden ? "eyeOff" : "eye"} />
      </button>
      {showHint && (
        <span className="privacy-toggle__hint" aria-hidden="true">
          {label}
        </span>
      )}
    </span>
  );
}
