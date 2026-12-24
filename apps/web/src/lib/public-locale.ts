import { normalizeLocale, type Locale } from "./messages";

const linkKey = "amuniva.link-locale";
const preferenceKey = "amuniva.public-locale";

export function publicLocale(search: string): Locale {
  const values = new URLSearchParams(search).getAll("lang");
  const link = values.length === 1 ? values[0] : null;
  if (link === "es" || link === "en") {
    try {
      sessionStorage.setItem(linkKey, link);
    } catch {
      // The link works even without storage.
    }
    return link;
  }
  try {
    const saved = localStorage.getItem(preferenceKey);
    if (saved === "es" || saved === "en") return saved;
  } catch {
    // Tab storage may still be available.
  }
  try {
    return normalizeLocale(sessionStorage.getItem(linkKey));
  } catch {
    return "es";
  }
}

export function rememberPublicLocale(locale: Locale) {
  try {
    localStorage.setItem(preferenceKey, locale);
  } catch {
    // The in-memory selection still applies during this visit.
  }
}
