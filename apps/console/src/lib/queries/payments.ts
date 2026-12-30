import { apiClient, unwrap, type ApiSchemas } from "@amuniva/api-client";
import { queryOptions } from "@tanstack/react-query";
import { searchPayments } from "../commands/payments";

const options = { gcTime: 0, retry: false, refetchOnWindowFocus: false };
export function payments(filter: ApiSchemas["ConsolePaymentFilter"]) {
  return queryOptions({
    ...options,
    queryKey: ["console", "payments", filter],
    queryFn: ({ signal }) => searchPayments(filter, signal),
  });
}
export function payment(paymentId: string) {
  return queryOptions({
    ...options,
    queryKey: ["console", "payment", paymentId],
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET("/console/api/v1/payments/{paymentId}", {
          params: { path: { paymentId } },
          signal,
        }),
      ),
  });
}
