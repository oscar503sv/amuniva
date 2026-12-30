import { apiClient, unwrap, type ApiSchemas } from "@amuniva/api-client";

export async function searchPayments(
  body: ApiSchemas["ConsolePaymentFilter"],
  signal: AbortSignal,
) {
  return unwrap(
    await apiClient.POST("/console/api/v1/payments/search", { body, signal }),
  );
}
export async function refund({
  paymentId,
  body,
}: {
  paymentId: string;
  body: ApiSchemas["ConsoleRefund"];
}) {
  await unwrap(
    await apiClient.POST("/console/api/v1/payments/{paymentId}/refund", {
      params: { path: { paymentId } },
      body,
    }),
  );
}
