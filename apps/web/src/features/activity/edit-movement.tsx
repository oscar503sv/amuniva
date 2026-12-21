import { useWriteMutation } from "../../lib/use-write-mutation";
import { invalidateSpaceFinance } from "../../lib/queries/finance";
import { ApiError, apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useQueryClient } from "@tanstack/react-query";
import { type DialogHandle, Alert, Button, Field, Select } from "@amuniva/ui";
import { useRef, useState } from "react";
import { useI18n } from "../../lib/i18n";
import { RetryWait } from "../../lib/retry-wait";
import type { useRetryWait } from "../../lib/retry-wait";
import { FinanceDialogActions, FinanceDialog } from "../finance";

export const movementDetailPath =
  "/api/v1/spaces/{spaceId}/transactions/{transactionId}";

export function EditMovement({
  spaceId,
  movement,
  categories,
  wait,
  onClose,
  onReverse,
}: {
  spaceId: string;
  movement: ApiSchemas["Movement"];
  categories: ApiSchemas["Category"][] | undefined;
  wait: ReturnType<typeof useRetryWait>;
  onClose: () => void;
  onReverse: () => void;
}) {
  const dialogRef = useRef<DialogHandle>(null);
  const { t } = useI18n();
  const client = useQueryClient();
  const supportsCategory =
    movement.type === "INCOME" || movement.type === "EXPENSE";
  const [initialCategory] = useState(movement.categoryId ?? "");
  const [initialDescription] = useState(movement.description ?? "");
  const [category, setCategory] = useState(initialCategory);
  const [description, setDescription] = useState(initialDescription);
  const [invalidDescription, setInvalidDescription] = useState(false);
  const edit = useWriteMutation({
    mutationFn: async (body: ApiSchemas["MovementPatch"]) =>
      unwrap(
        await apiClient.PATCH(movementDetailPath, {
          params: { path: { spaceId, transactionId: movement.id } },
          body,
        }),
      ),
    onError: wait.block,
    onSuccess: (updated) => {
      client.setQueryData(
        ["finance", spaceId, "transaction", movement.id],
        updated,
      );
      void invalidateSpaceFinance(client, spaceId);
      dialogRef.current?.close();
    },
  });
  const options = categories?.filter(
    (item) => item.active && item.kind === movement.type,
  );
  const changed =
    category !== initialCategory || description !== initialDescription;

  return (
    <FinanceDialog
      ref={dialogRef}
      privateMovement
      title={t.editMovement}
      closeDisabled={edit.isPending}
      onClose={onClose}
    >
      <form
        className="finance-form"
        onSubmit={(event) => {
          event.preventDefault();
          if (!changed || edit.isPending || wait.blocked) return;
          const body: ApiSchemas["MovementPatch"] = {};
          if (category !== initialCategory) body.categoryId = category || null;
          if (description !== initialDescription) {
            const normalized = description.normalize("NFC").trim();
            if (
              !normalized ||
              [...normalized].length > 500 ||
              /[^\p{L}\p{M}\p{N}\p{P}\p{S}\p{Zs}]/u.test(description)
            ) {
              setInvalidDescription(true);
              return;
            }
            body.description = normalized;
          }
          wait.clear();
          edit.mutate(body);
        }}
      >
        {supportsCategory && (
          <label>
            {t.filterCategory}
            <Select
              value={category}
              disabled={edit.isPending || !categories}
              onChange={(event) => setCategory(event.target.value)}
            >
              <option value="">{t.categoryPlaceholder}</option>
              {initialCategory &&
                !options?.some((item) => item.id === initialCategory) && (
                  <option value={initialCategory} disabled>
                    {categories?.find((item) => item.id === initialCategory)
                      ?.name ?? t.unknownCategory}
                  </option>
                )}
              {options?.map(({ id, name }) => (
                <option key={id} value={id}>
                  {name}
                </option>
              ))}
            </Select>
          </label>
        )}
        <Field
          label={t.editDescription}
          value={description}
          disabled={edit.isPending}
          error={invalidDescription ? t.invalidEditDescription : undefined}
          onChange={(event) => {
            setInvalidDescription(false);
            setDescription(event.target.value);
          }}
        />
        <Alert>
          {edit.isError && !wait.wait
            ? edit.error instanceof ApiError &&
              edit.error.code === "MOVEMENT_NOT_EDITABLE"
              ? t.movementNotEditable
              : t.genericError
            : undefined}
        </Alert>
        <RetryWait wait={wait.wait} />
        <FinanceDialogActions>
          <Button
            type="submit"
            busy={edit.isPending}
            disabled={!changed || wait.blocked}
          >
            {t.save}
          </Button>
        </FinanceDialogActions>
      </form>
      <p>{t.reverseToCorrect}</p>
      <Button
        variant="secondary"
        icon="reverse"
        disabled={edit.isPending}
        onClick={() => dialogRef.current?.close(onReverse)}
      >
        {t.reverse}
      </Button>
    </FinanceDialog>
  );
}
