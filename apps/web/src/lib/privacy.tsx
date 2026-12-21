import { useQuery } from "@tanstack/react-query";
import { sessionIdentityQuery } from "./profile";
import { createContext, use, useEffect, useState } from "react";
import type { ReactNode } from "react";
import { formatMoney } from "./format";
import { useI18n } from "./i18n";
import type { Locale } from "./messages";

const storageKey = "amuniva:hide-amounts";
const Privacy = createContext({ hidden: false, toggle: () => {} });

export function clearPrivacyOverride() {
  try {
    sessionStorage.removeItem(storageKey);
  } catch {
    // Storage can be unavailable in restricted browser contexts.
  }
}

function readPreference(): string | null {
  try {
    return sessionStorage.getItem(storageKey);
  } catch {
    return null;
  }
}

export function PrivacyProvider({
  defaultHidden,
  children,
}: {
  defaultHidden: boolean;
  children: ReactNode;
}) {
  // The access watcher already loads this query. Never restore a reveal
  // until both the owner and the absolute session expiry match.
  const { data } = useQuery({ ...sessionIdentityQuery, enabled: false });
  const scope =
    data?.userId && data.expiresAt
      ? `${data.userId}/${data.expiresAt}`
      : undefined;
  const [saved] = useState(readPreference);
  const [override, setOverride] = useState<{
    scope?: string;
    hidden: boolean;
  }>();
  // A click can precede the initial identity response.
  if (override && !override.scope && scope) setOverride({ ...override, scope });
  const restored =
    scope && saved === `${scope}:false`
      ? false
      : scope && saved === `${scope}:true`
        ? true
        : undefined;
  const current = override?.scope === scope ? override?.hidden : undefined;
  const hidden =
    current ?? restored ?? (saved && !scope ? true : defaultHidden);

  useEffect(() => {
    if (!scope) return;
    if (current === undefined) {
      if (saved && restored === undefined) clearPrivacyOverride();
      return;
    }
    try {
      sessionStorage.setItem(storageKey, `${scope}:${current}`);
    } catch {
      // The override still applies while the provider is mounted.
    }
  }, [current, restored, saved, scope]);

  function toggle() {
    setOverride({ scope, hidden: !hidden });
  }

  return <Privacy value={{ hidden, toggle }}>{children}</Privacy>;
}

export function usePrivacy() {
  return use(Privacy);
}

export function useMoneyFormat() {
  const { hidden } = usePrivacy();
  const { t } = useI18n();

  function visualMoney(
    minor: string,
    locale: Locale,
    currency?: string,
    showPlus = false,
  ) {
    return formatMoney(minor, locale, currency, { hidden, showPlus });
  }

  function moneyText(minor: string, locale: Locale, currency?: string) {
    return hidden ? t.amountHidden : visualMoney(minor, locale, currency);
  }

  function renderMoney(
    minor: string,
    locale: Locale,
    currency?: string,
    showPlus = false,
  ) {
    const value = visualMoney(minor, locale, currency, showPlus);
    return hidden ? (
      <>
        <span aria-hidden="true">{value}</span>
        <span className="visually-hidden">{t.amountHidden}</span>
      </>
    ) : (
      value
    );
  }

  return { hidden, visualMoney, moneyText, renderMoney };
}
