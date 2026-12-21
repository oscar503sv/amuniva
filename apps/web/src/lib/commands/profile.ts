import { request, type Profile, type ProfilePatch } from "../api";

export function updatePreferredLocale(
  preferredLocale: Profile["preferredLocale"],
) {
  return updateProfile({ preferredLocale });
}

export function updateRemindersEnabled(remindersEnabled: boolean) {
  return updateProfile({ remindersEnabled });
}

export async function updateProfile(patch: ProfilePatch): Promise<Profile> {
  const response = await request("/me/profile", {
    method: "PATCH",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(patch),
  });
  return response.json();
}
