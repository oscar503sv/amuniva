import { browserLocale, type Locale } from "./messages";

const key = "amuniva.link-locale";

export function publicLocale(search: string, language: string): Locale {
  const values = new URLSearchParams(search).getAll("lang");
  let locale = values.length === 1 ? values[0] : null;
  try {
    if (locale === "es" || locale === "en") sessionStorage.setItem(key, locale);
    else locale = sessionStorage.getItem(key);
  } catch {
    // A link still selects the language when storage is blocked.
  }
  return locale === "es" || locale === "en" ? locale : browserLocale(language);
}
