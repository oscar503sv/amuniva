import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { useWriteMutation } from "./use-write-mutation";

it("shares the first promise even when a second submission has different variables", async () => {
  const client = new QueryClient();
  let finish!: (value: string) => void;
  const pending = new Promise<string>((resolve) => {
    finish = resolve;
  });
  const write = vi.fn(async (value: string) =>
    value === "first" ? pending : value,
  );
  const ignored = vi.fn();
  const { result } = renderHook(() => useWriteMutation({ mutationFn: write }), {
    wrapper: ({ children }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  });

  await act(async () => {
    const first = result.current.mutateAsync("first");
    const second = result.current.mutateAsync("second", { onSuccess: ignored });
    expect(second).toBe(first);
    finish("saved");
    await expect(second).resolves.toBe("saved");
  });
  expect(write).toHaveBeenCalledOnce();
  expect(ignored).not.toHaveBeenCalled();

  await act(async () => {
    await expect(result.current.mutateAsync("second")).resolves.toBe("second");
  });
  expect(write).toHaveBeenCalledTimes(2);
});
