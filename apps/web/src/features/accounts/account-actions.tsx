import { Icon } from "@amuniva/ui";
import type { IconName } from "@amuniva/ui";
import { useEffect, useId, useRef, useState } from "react";
import type { KeyboardEvent, ReactNode } from "react";
import { useI18n } from "../../lib/i18n";
import "./account-actions.css";

export type AccountManagementAction = {
  id: string;
  label: string;
  icon: IconName;
  tone?: "danger";
  disabled?: boolean;
  onSelect: () => void;
};

type FocusTarget = "first" | "last";

function menuItems(menu: HTMLDivElement | null) {
  if (!menu) return [];
  return Array.from(
    menu.querySelectorAll<HTMLButtonElement>('[role="menuitem"]'),
  ).filter(
    (item) => !item.disabled && item.getAttribute("aria-disabled") !== "true",
  );
}

export function AccountActions({
  domainActions = [],
  managementActions,
}: {
  domainActions?: ReactNode[];
  managementActions: AccountManagementAction[];
}) {
  const { t } = useI18n();
  const triggerId = useId();
  const menuId = useId();
  const wrapperRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const focusOnOpen = useRef<FocusTarget | null>(null);
  const [open, setOpen] = useState(false);
  const hasDomain = domainActions.length > 0;
  const hasManagement = managementActions.length > 0;

  useEffect(() => {
    if (!open) return;
    const target = focusOnOpen.current;
    focusOnOpen.current = null;
    if (target) {
      const items = menuItems(menuRef.current);
      (target === "last" ? items.at(-1) : items[0])?.focus({
        preventScroll: true,
      });
    }
    const closeOutside = (event: Event) => {
      if (
        event.target instanceof Node &&
        !wrapperRef.current?.contains(event.target)
      ) {
        setOpen(false);
      }
    };
    document.addEventListener("pointerdown", closeOutside);
    document.addEventListener("focusin", closeOutside);
    return () => {
      document.removeEventListener("pointerdown", closeOutside);
      document.removeEventListener("focusin", closeOutside);
    };
  }, [open]);

  if (!hasDomain && !hasManagement) return null;

  const openMenu = (target: FocusTarget | null) => {
    if (open) {
      if (!target) return;
      const items = menuItems(menuRef.current);
      (target === "last" ? items.at(-1) : items[0])?.focus({
        preventScroll: true,
      });
      return;
    }
    focusOnOpen.current = target;
    setOpen(true);
  };

  const closeMenu = (restoreFocus = false) => {
    setOpen(false);
    if (restoreFocus) triggerRef.current?.focus({ preventScroll: true });
  };

  const select = (action: AccountManagementAction) => {
    setOpen(false);
    triggerRef.current?.focus({ preventScroll: true });
    action.onSelect();
  };

  const handleTriggerKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      openMenu(event.key === "ArrowUp" ? "last" : "first");
    } else if (event.key === "Escape" && open) {
      event.preventDefault();
      closeMenu(true);
    }
  };

  const handleMenuKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      closeMenu(true);
      return;
    }
    if (event.key === "Tab") {
      setOpen(false);
      return;
    }
    if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
    const items = menuItems(menuRef.current);
    if (items.length === 0) return;
    event.preventDefault();
    const current = items.indexOf(document.activeElement as HTMLButtonElement);
    let next = 0;
    if (event.key === "End") next = items.length - 1;
    else if (event.key === "ArrowUp")
      next = current <= 0 ? items.length - 1 : current - 1;
    else if (event.key === "ArrowDown")
      next = current < 0 || current === items.length - 1 ? 0 : current + 1;
    items[next]?.focus({ preventScroll: true });
  };

  return (
    <div className="account-actions">
      {hasDomain && (
        <div
          className="account-actions__domain"
          data-count={Math.min(domainActions.length, 4)}
        >
          {domainActions.map((action, index) => (
            <div className="account-actions__action" key={index}>
              {action}
            </div>
          ))}
        </div>
      )}
      {hasManagement && (
        <div className="account-actions__manage" ref={wrapperRef}>
          <button
            id={triggerId}
            type="button"
            className="ui-button ui-button--quiet account-actions__trigger"
            ref={triggerRef}
            aria-haspopup="menu"
            aria-expanded={open}
            aria-controls={open ? menuId : undefined}
            onClick={(event) => {
              if (open) {
                closeMenu();
                return;
              }
              focusOnOpen.current = event.detail === 0 ? "first" : null;
              setOpen(true);
            }}
            onKeyDown={handleTriggerKeyDown}
          >
            <span className="ui-button__label">
              <Icon name="more" />
              {t.moreActions}
            </span>
          </button>
          {open && (
            <div
              id={menuId}
              className="account-actions__menu"
              role="menu"
              aria-labelledby={triggerId}
              tabIndex={-1}
              ref={menuRef}
              onKeyDown={handleMenuKeyDown}
            >
              {managementActions.map((action) => (
                <button
                  key={action.id}
                  type="button"
                  role="menuitem"
                  tabIndex={-1}
                  disabled={action.disabled}
                  data-tone={action.tone}
                  onClick={() => select(action)}
                >
                  <Icon name={action.icon} />
                  <span>{action.label}</span>
                </button>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
