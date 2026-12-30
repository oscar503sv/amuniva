import { apiClient, unwrap, type ApiSchemas } from "@amuniva/api-client";
import type { QueryClient } from "@tanstack/react-query";
import { idempotentWrite } from "../idempotent-write";
import { sessionIdentityQuery } from "../profile";

export async function checkout(
  client: QueryClient,
  term: ApiSchemas["PlusChoice"]["term"],
) {
  const { userId } = await client.fetchQuery(sessionIdentityQuery);
  const body = { term };
  return idempotentWrite(client, userId, "plus", body, async (key) =>
    unwrap(
      await apiClient.POST("/api/v1/me/plus/checkout", {
        params: { header: { "Idempotency-Key": key } },
        body,
      }),
    ),
  );
}
export async function confirmPayment(raw: string) {
  const params = new URLSearchParams(raw);
  const field = (name: string) =>
    params.getAll(name).length === 1 ? (params.get(name) ?? "") : "";
  const body = {
    order: field("identificadorEnlaceComercio"),
    transaction: field("idTransaccion"),
    link: field("idEnlace"),
    amount: field("monto"),
    hash: field("hash"),
  };
  return unwrap(await apiClient.POST("/api/v1/me/plus/return", { body }));
}
