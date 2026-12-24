import { createContext, useContext, useState } from "react";
import type { ReactNode } from "react";
import { messages } from "./messages";
import type { Locale } from "./messages";

const LocaleContext = createContext<{
  locale: Locale;
  setLocale: (locale: Locale) => void;
} | null>(null);

export function I18n({
  initial,
  onChange,
  children,
}: {
  initial: Locale;
  onChange?: (locale: Locale) => void;
  children: ReactNode;
}) {
  const [chosen, setChosen] = useState<Locale>();
  const locale = chosen ?? initial;
  function setLocale(next: Locale) {
    setChosen(next);
    onChange?.(next);
  }
  return (
    <LocaleContext.Provider value={{ locale, setLocale }}>
      {children}
    </LocaleContext.Provider>
  );
}

export function useI18n() {
  const state = useContext(LocaleContext);
  if (!state) throw new Error("I18n provider required");
  return { ...state, t: messages[state.locale] };
}
