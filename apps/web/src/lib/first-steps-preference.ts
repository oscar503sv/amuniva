// A personal space is permanent and belongs to exactly one user. Keep its
// identifier, the profile and all progress out of browser storage.
export async function firstStepsPreference(spaceId: string) {
  try {
    const bytes = new TextEncoder().encode("first-steps:" + spaceId);
    const hash = await crypto.subtle.digest("SHA-256", bytes);
    const key =
      "amuniva.first-steps." +
      btoa(String.fromCharCode(...new Uint8Array(hash)));
    return { key, hidden: localStorage.getItem(key) === "hidden" };
  } catch {
    return { key: null, hidden: false };
  }
}

export function hideFirstSteps(key: string | null) {
  try {
    if (key) localStorage.setItem(key, "hidden");
  } catch {
    // The current view still dismisses the card when storage is full.
  }
}
