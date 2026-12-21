import {
  createContext,
  useContext,
  useEffect,
  useState,
  type ReactNode,
} from "react";
import { messages } from "./catalogs/messages";
type Locale = keyof typeof messages;
const Language = createContext<Locale>("es");
export function useI18n() {
  const locale = useContext(Language);
  return { locale, t: messages[locale] };
}
export function LanguageProvider({ children }: { children: ReactNode }) {
  const [locale, setLocale] = useState<Locale>(
    navigator.language.startsWith("es") ? "es" : "en",
  );
  const t = messages[locale];
  useEffect(() => {
    document.documentElement.lang = locale;
    document.title = t.brand + " · " + t.console;
  }, [locale, t]);
  const next = locale === "es" ? "en" : "es";
  return (
    <Language.Provider value={locale}>
      <header>
        <strong>{t.brand}</strong>
        <span>{t.console}</span>
        <button type="button" lang={next} onClick={() => setLocale(next)}>
          {t.lang}
        </button>
      </header>
      {children}
    </Language.Provider>
  );
}
