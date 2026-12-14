// csvCell zet een waarde tussen aanhalingstekens en zet een ' voor wat
// Excel als formule zou lezen. Getallen gaan ongewijzigd.
export function csvCell(v: string | number | boolean | null | undefined) {
  if (v == null) return "";
  if (typeof v === "number" || typeof v === "boolean") return String(v);
  const safe = /^[=+\-@\t\r]/.test(v) ? "'" + v : v;
  return `"${safe.replace(/"/g, '""')}"`;
}

// csvText maakt een CSV met kopregel, regels gescheiden door CRLF.
export function csvText(
  head: string[],
  rows: (string | number | boolean | null | undefined)[][],
) {
  return (
    [
      head.map(csvCell).join(","),
      ...rows.map((r) => r.map(csvCell).join(",")),
    ].join("\r\n") + "\r\n"
  );
}

// saveCsv laat de browser de CSV als bestand bewaren.
export function saveCsv(filename: string, body: string) {
  const url = URL.createObjectURL(
    new Blob([body], { type: "text/csv;charset=utf-8" }),
  );
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}
