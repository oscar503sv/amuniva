import { postAuth } from "../api";

export function registerAccount(payload: Record<string, string>) {
  return postAuth("register", payload);
}
