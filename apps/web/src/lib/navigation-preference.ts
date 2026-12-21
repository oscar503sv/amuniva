import { useState } from "react";
export function usePreference(name: string, fallback: boolean) {
  const key = `amuniva.navigation.${name}`;
  const [value, setValue] = useState(() => {
    try {
      const stored = localStorage.getItem(key);
      return stored === null ? fallback : stored === "true";
    } catch {
      return fallback;
    }
  });
  function toggle() {
    try {
      localStorage.setItem(key, String(!value));
    } catch {
      // Navigation remains usable when browser storage is unavailable.
    }
    setValue(!value);
  }
  return [value, toggle] as const;
}
