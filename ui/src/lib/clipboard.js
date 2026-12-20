export async function copyToClipboard(
  value,
  {
    clipboard = typeof navigator !== "undefined" ? navigator.clipboard : null,
    doc = typeof document !== "undefined" ? document : null,
  } = {},
) {
  const text = value == null ? "" : String(value);
  if (!text) return false;

  if (clipboard?.writeText) {
    await clipboard.writeText(text);
    return true;
  }

  if (!doc?.createElement || !doc?.body) {
    throw new Error("Clipboard API unavailable");
  }

  const ta = doc.createElement("textarea");
  ta.value = text;
  ta.style.position = "fixed";
  ta.style.opacity = "0";
  doc.body.appendChild(ta);
  try {
    ta.select();
    const ok = doc.execCommand("copy");
    if (!ok) {
      throw new Error("Clipboard copy failed");
    }
    return true;
  } finally {
    ta.remove();
  }
}
