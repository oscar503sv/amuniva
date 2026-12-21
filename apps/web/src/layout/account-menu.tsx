import { Avatar, Button, Icon } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useEffect, useId, useRef, useState, type KeyboardEvent } from "react";
import type { Profile } from "../lib/api";
import { useI18n } from "../lib/i18n";
import "./account-menu.css";

export function AccountMenu({
  profile,
  busy,
  disabled,
  onLogout,
}: {
  profile: Profile;
  busy: boolean;
  disabled: boolean;
  onLogout: () => void;
}) {
  const { t } = useI18n();
  const name = profile.displayName !== profile.email && profile.displayName;
  const menuId = useId();
  const container = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const first = useRef<HTMLAnchorElement>(null);
  const last = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const startAtEnd = useRef(false);

  function close() {
    setOpen(false);
    trigger.current?.focus({ preventScroll: true });
  }

  useEffect(() => {
    if (!open) return;
    const target = startAtEnd.current && !last.current?.disabled ? last : first;
    target.current?.focus();
    const dismiss = (event: Event) => {
      if (
        event.target instanceof Node &&
        !container.current?.contains(event.target)
      ) {
        // A click on empty space can focus the main landmark before the
        // click reaches us. Keep focus on a newly chosen control instead.
        if (event.type === "click") close();
        else if (
          event.target instanceof HTMLElement &&
          event.target.tabIndex >= 0
        )
          setOpen(false);
      }
    };
    document.addEventListener("click", dismiss, true);
    document.addEventListener("focusin", dismiss);
    return () => {
      document.removeEventListener("click", dismiss, true);
      document.removeEventListener("focusin", dismiss);
    };
  }, [open]);

  function handleKey(event: KeyboardEvent<HTMLElement>) {
    if (open && (event.key === "Escape" || event.key === "Tab")) {
      if (event.key === "Escape") {
        event.preventDefault();
        event.stopPropagation();
      }
      close();
      return;
    }
    const arrow = event.key === "ArrowDown" || event.key === "ArrowUp";
    if (!open && arrow) {
      event.preventDefault();
      startAtEnd.current = event.key === "ArrowUp";
      setOpen(true);
    } else if (open && (arrow || event.key === "Home" || event.key === "End")) {
      event.preventDefault();
      const toEnd =
        event.key === "End" || (arrow && event.target === first.current);
      (toEnd && !disabled ? last : first).current?.focus();
    } else if (event.key === " " && event.target === first.current) {
      event.preventDefault();
      first.current?.click();
    }
  }

  const avatar = (
    <Avatar
      size="sm"
      displayName={profile.displayName}
      email={profile.email}
      icon={profile.avatarIcon}
      color={profile.avatarColor}
    />
  );
  return (
    <div ref={container} className="account-menu">
      <button
        type="button"
        ref={trigger}
        onKeyDown={handleKey}
        className="account-menu__trigger"
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? menuId : undefined}
        aria-label={[t.accountMenu, name, profile.email]
          .filter(Boolean)
          .join(" ")}
        onClick={() => {
          startAtEnd.current = false;
          if (open) close();
          else setOpen(true);
        }}
      >
        {avatar}
      </button>
      {open && (
        <div className="account-menu__panel">
          <div className="account-menu__identity">
            {avatar}
            <div>
              {name && <strong>{name}</strong>}
              <span>{profile.email}</span>
            </div>
          </div>
          <div
            role="menu"
            tabIndex={-1}
            id={menuId}
            aria-label={t.accountMenu}
            onKeyDown={handleKey}
          >
            <Link
              ref={first}
              className="account-menu__profile"
              role="menuitem"
              tabIndex={-1}
              to="/app/settings/profile"
              onClick={close}
            >
              <Icon name="profile" />
              {t.settingsNavigation}
              <Icon name="next" />
            </Link>
            <div role="separator" />
            <Button
              ref={last}
              role="menuitem"
              tabIndex={-1}
              variant="quiet"
              icon="logout"
              aria-label={t.logout}
              busy={busy}
              disabled={disabled}
              onClick={() => {
                close();
                onLogout();
              }}
            >
              {t.logout}
            </Button>
          </div>
        </div>
      )}
    </div>
  );
}
