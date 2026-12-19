import { createContext, use, useState } from "react";
import type { ReactNode } from "react";
import { formatMoney } from "./format";
import { useI18n } from "./i18n";
import type { Locale } from "./messages";

const storageKey = "amuniva:hide-amounts";
const Privacy = createContext({ hidden: false, toggle: () => {} });

function readPreference(): boolean | null {
  try {
    const saved = sessionStorage.getItem(storageKey);
    if (saved === "true" || saved === "false") return saved === "true";
  } catch {
    // Storage can be unavailable in restricted browser contexts.
  }
  return null;
}

export function PrivacyProvider({
  defaultHidden,
  children,
}: {
  defaultHidden: boolean;
  children: ReactNode;
}) {
  const [override, setOverride] = useState(readPreference);
  const hidden = override ?? defaultHidden;

  function toggle() {
    const next = !hidden;
    setOverride(next);
    try {
      sessionStorage.setItem(storageKey, String(next));
    } catch {
      // The override still applies while the provider is mounted.
    }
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
