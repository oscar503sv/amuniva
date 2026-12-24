import { useWriteMutation } from "@amuniva/query-hooks";
import { useQueryClient } from "@tanstack/react-query";
import { me } from "./queries";
import { message } from "./errors";
import { useRetryWait } from "./retry-wait";

export function useCommand<T, V = void>(
  mutationFn: (input: V) => Promise<T>,
  onSuccess?: (data: T) => void | Promise<void>,
  retryKey?: (input: V) => string,
) {
  const wait = useRetryWait();
  const client = useQueryClient();
  const mutation = useWriteMutation<T, V>({
    mutationFn,
    gcTime: 0,
    retry: false,
    onSuccess,
    onError(error, input) {
      wait.block(error, retryKey?.(input));
      if (message(error) === "expired") client.setQueryData(me.queryKey, null);
    },
  });
  return { ...mutation, wait };
}
