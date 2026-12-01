const numFmt = new Intl.NumberFormat();

export function toEpochMs(ts) {
  const n = Number(ts);
  if (!Number.isFinite(n) || n <= 0) return 0;
  // Values below 1e11 are Unix seconds; values >= 1e11 are Unix milliseconds.
  return n < 1e11 ? n * 1000 : n;
}

export function formatRelative(ts) {
  const ms = toEpochMs(ts);
  if (!ms) return "Never";
  const diffSec = Math.round((Date.now() - ms) / 1000);
  if (diffSec < 5) return "just now";
  if (diffSec < 60) return `${diffSec}s ago`;
  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) return `${diffMin}m ago`;
  const diffHr = Math.floor(diffMin / 60);
  if (diffHr < 24) return `${diffHr}h ago`;
  const diffDay = Math.floor(diffHr / 24);
  if (diffDay < 30) return `${diffDay}d ago`;
  return formatShortDate(ms);
}

const pad2 = (n) => String(n).padStart(2, "0");

export function formatDateTime(ts) {
  const ms = toEpochMs(ts);
  if (!ms) return "—";
  const d = new Date(ms);
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`;
}

export function formatShortDate(ts) {
  const ms = toEpochMs(ts);
  if (!ms) return "—";
  return new Date(ms).toLocaleDateString(undefined, {
    month: "short",
    day: "numeric",
    year: "numeric",
  });
}

export function formatBucketTime(ts) {
  const ms = toEpochMs(ts);
  if (!ms) return "";
  const d = new Date(ms);
  return `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
}

export function formatDurationMs(ms) {
  const n = Number(ms ?? 0);
  if (!Number.isFinite(n) || n <= 0) return "<1ms";
  if (n < 1000) return `${Math.round(n)}ms`;
  return `${(n / 1000).toFixed(2)}s`;
}

export function formatDurationUs(us) {
  const n = Number(us ?? 0);
  if (!Number.isFinite(n) || n <= 0) return "<1µs";
  if (n < 1000) return `${Math.round(n)}µs`;
  if (n < 1_000_000) return `${(n / 1000).toFixed(1)}ms`;
  return `${(n / 1_000_000).toFixed(2)}s`;
}

export function formatBytes(bytes) {
  const n = Number(bytes ?? 0);
  if (!Number.isFinite(n) || n <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let idx = 0;
  let val = n;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val < 10 && idx > 0 ? val.toFixed(1) : Math.round(val)} ${units[idx]}`;
}

export function formatNumber(n) {
  return numFmt.format(Number(n ?? 0));
}

export function isIPv6(ip) {
  return typeof ip === "string" && ip.includes(":");
}

export function recordBadges(record) {
  if (!record) return [];
  const badges = [
    record.ephemeral
      ? { label: "Ephemeral", tone: "warning", dot: true }
      : { label: "Persisted", tone: "outline" },
  ];
  if (record.isAlias) {
    badges.push({ label: "Alias", tone: "brand" });
    return badges;
  }
  const ip = record.ip || record.ips?.[0] || "";
  if (!ip) {
    badges.push({ label: "Unset", tone: "neutral" });
  } else if (isIPv6(ip)) {
    badges.push({ label: "IPv6", tone: "brand" });
  } else {
    badges.push({ label: "IPv4", tone: "success" });
  }
  return badges;
}

export function deliveryKindLabel(kind) {
  if (kind === "ddns") return "DDNS";
  if (kind === "webhook") return "Webhook";
  if (kind === "touch") return "Touch";
  return kind || "Delivery";
}

export function deliveryOutcomeLabel(d) {
  if (!d) return "";
  const isOk = d.status === "ok";
  if (d.httpStatus > 0) {
    return `${d.httpStatus} ${isOk ? "OK" : "Error"}`;
  }
  return isOk ? "OK" : "Error";
}

export function deliveryStatusLabel(d) {
  if (!d) return "";
  return `${deliveryOutcomeLabel(d)} · ${formatDurationMs(d.durationMs)}`;
}
