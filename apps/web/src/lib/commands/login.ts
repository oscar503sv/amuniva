import { postAuth } from "../api";
export async function verifyLogin(email: string, code: string) {
  await postAuth("login/verify", { email, code });
}
