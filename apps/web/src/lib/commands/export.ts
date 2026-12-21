import { apiClient, unwrap, type ApiSchemas } from "@amuniva/api-client";

export async function downloadExport(body: ApiSchemas["ExportRequest"]) {
  const result = await apiClient.POST("/api/v1/me/export", {
    body,
    parseAs: "blob",
    cache: "no-store",
  });
  const blob = await unwrap(result);
  const disposition = result.response.headers.get("Content-Disposition");
  const name = disposition?.match(
    /^attachment; filename="(amuniva-\d{4}-\d{2}-\d{2}\.zip)"$/,
  )?.[1];
  if (!name || blob.type !== "application/zip" || !blob.size)
    throw new Error("Invalid export response");
  // v1 uses no ZIP comment. Reject a truncated stream even if a proxy
  // converted the upstream disconnect into a successful HTTP response.
  const end = new Uint8Array(await blob.slice(-22).arrayBuffer());
  if (end.length !== 22 || new DataView(end.buffer).getUint32(0) !== 0x504b0506)
    throw new Error("Incomplete export");
  const url = URL.createObjectURL(blob);
  try {
    const link = document.createElement("a");
    link.download = name;
    link.href = url;
    link.click();
  } finally {
    URL.revokeObjectURL(url);
  }
}
