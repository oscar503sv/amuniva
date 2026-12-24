import {
  createContext,
  useContext,
  useEffect,
  useState,
  type ReactNode,
} from "react";
import { messages } from "./catalogs/messages";
type Locale = keyof typeof messages;
const Language = createContext<{ locale: Locale; toggle: () => void }>({
  locale: "es",
  toggle: () => {},
});
export function useI18n() {
  const { locale, toggle } = useContext(Language);
  return { locale, toggle, t: messages[locale] };
}
export function LanguageProvider({ children }: { children: ReactNode }) {
  const [locale, setLocale] = useState<Locale>(
    navigator.language.startsWith("es") ? "es" : "en",
  );
  useEffect(() => {
    document.documentElement.lang = locale;
  }, [locale]);
  return (
    <Language.Provider
      value={{ locale, toggle: () => setLocale(locale === "es" ? "en" : "es") }}
    >
      {children}
    </Language.Provider>
  );
}
export function useTitle(title: string) {
  const { t } = useI18n();
  useEffect(() => {
    const previous = document.title;
    document.title = title + " · " + t.brand;
    return () => {
      document.title = previous;
    };
  }, [title, t]);
}
