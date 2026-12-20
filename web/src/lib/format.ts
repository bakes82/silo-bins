export function formatLimit(n: number | null | undefined, suffix = ""): string {
  if (!n || n <= 0) return "Unlimited";
  return suffix ? `${n} ${suffix}` : String(n);
}

export function normalizeQualityValue(raw: string | null | undefined): string {
  const lower = (raw ?? "").trim().toLowerCase();
  if (!lower) return "";
  if (lower === "2160p" || lower === "4k") return "4k";
  if (lower === "1440p") return "1440p";
  if (lower === "1080p") return "1080p";
  if (lower === "720p") return "720p";
  if (lower === "480p") return "480p";
  if (lower === "original") return "original";
  return lower;
}

export function safeHttpUrl(raw: string | null | undefined): string | null {
  const trimmed = (raw ?? "").trim();
  if (!trimmed) return null;
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
      return null;
    }
    return parsed.toString();
  } catch {
    return null;
  }
}

export function formatQuality(q: string | null | undefined): string {
  if (!q || q.trim() === "") return "Original";
  const lower = q.trim().toLowerCase();
  if (lower === "4k" || lower === "2160p") return "4K";
  return lower.toUpperCase();
}

export function formatEvictionPolicy(policy: string | null | undefined): string {
  switch (policy) {
    case "longest_remaining":
      return "Longest remaining";
    case "shortest_remaining":
      return "Shortest remaining";
    case "newest_started":
      return "Newest started";
    case "oldest_started":
      return "Oldest started";
    case "none":
    case "":
    case null:
    case undefined:
      return "No eviction";
    default:
      return policy.replaceAll("_", " ");
  }
}

export function formatBudgetMode(mode: string | null | undefined): string {
  return mode === "strict_seats" ? "Strict Seats" : "Oversubscribed";
}

export function formatRemaining(seconds: number | undefined): string {
  if (!seconds || seconds <= 0) return "—";
  const totalMins = Math.max(1, Math.round(seconds / 60));
  const hrs = Math.floor(totalMins / 60);
  const mins = totalMins % 60;
  if (hrs > 0) return `${hrs}h ${mins}m left`;
  return `${mins}m left`;
}

export function formatRelativeTime(iso: string | undefined | null): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const diffSec = Math.round((Date.now() - d.getTime()) / 1000);
  if (Math.abs(diffSec) < 45) return "just now";
  const diffMin = Math.round(diffSec / 60);
  if (Math.abs(diffMin) < 60) {
    return diffMin > 0 ? `${diffMin}m ago` : `in ${-diffMin}m`;
  }
  const diffHr = Math.round(diffMin / 60);
  if (Math.abs(diffHr) < 24) {
    return diffHr > 0 ? `${diffHr}h ago` : `in ${-diffHr}h`;
  }
  const diffDay = Math.round(diffHr / 24);
  if (Math.abs(diffDay) < 14) {
    return diffDay > 0 ? `${diffDay}d ago` : `in ${-diffDay}d`;
  }
  return d.toLocaleDateString(undefined, { month: "short", day: "numeric", year: "numeric" });
}

export function formatDateTime(iso: string | undefined | null): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString(undefined, {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}

export function formatFrozenUntil(iso: string | null | undefined): string {
  if (!iso) return "Until manually unpaused";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime()) || d.getUTCFullYear() >= 2100) {
    return "Until manually unpaused";
  }
  return `Until ${formatDateTime(iso)} (${formatRelativeTime(iso)})`;
}

export function pct(used: number, max: number): number {
  if (!max || max <= 0) return 0;
  return Math.min(100, Math.max(0, Math.round((used / max) * 100)));
}

export function formatMinutes(
  minutes: number | null | undefined,
  zeroLabel = "0m",
): string {
  if (minutes == null || !Number.isFinite(minutes) || minutes <= 0) {
    return zeroLabel;
  }
  const total = Math.round(minutes);
  if (total < 60) return `${total}m`;
  const hrs = Math.floor(total / 60);
  const mins = total % 60;
  return `${hrs}h ${String(mins).padStart(2, "0")}m`;
}

export function formatTime12h(hhmm: string | undefined | null): string {
  if (!hhmm) return "—";
  const parts = hhmm.split(":");
  if (parts.length < 2) return hhmm;
  const h = Number.parseInt(parts[0], 10);
  const m = Number.parseInt(parts[1], 10);
  if (Number.isNaN(h) || Number.isNaN(m)) return hhmm;
  const suffix = h >= 12 ? "PM" : "AM";
  const hour12 = h % 12 === 0 ? 12 : h % 12;
  return `${hour12}:${String(m).padStart(2, "0")} ${suffix}`;
}

const DAY_NAMES = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"] as const;

export function formatScheduleDays(days: number[] | null | undefined): string {
  const unique = Array.from(
    new Set((days ?? []).filter((d) => Number.isInteger(d) && d >= 0 && d <= 6)),
  ).sort((a, b) => a - b);

  if (unique.length === 0) return "No days";
  if (unique.length === 7) return "Daily";
  if (unique.length === 2 && unique[0] === 0 && unique[1] === 6) return "Sat–Sun";

  const ranges: string[] = [];
  let start = unique[0];
  let prev = unique[0];
  for (let i = 1; i < unique.length; i++) {
    const cur = unique[i];
    if (cur === prev + 1) {
      prev = cur;
    } else {
      ranges.push(
        start === prev
          ? DAY_NAMES[start]
          : `${DAY_NAMES[start]}–${DAY_NAMES[prev]}`,
      );
      start = cur;
      prev = cur;
    }
  }
  ranges.push(
    start === prev ? DAY_NAMES[start] : `${DAY_NAMES[start]}–${DAY_NAMES[prev]}`,
  );
  return ranges.join(", ");
}

export function formatScheduleWindow(window: {
  days: number[];
  start_time: string;
  end_time: string;
}): string {
  return `${formatScheduleDays(window.days)} ${formatTime12h(window.start_time)}–${formatTime12h(window.end_time)}`;
}

export function todayDateInTimezone(timezone: string | undefined | null): string {
  try {
    return new Intl.DateTimeFormat("en-CA", {
      timeZone: timezone || undefined,
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
    }).format(new Date());
  } catch {
    return new Date().toISOString().slice(0, 10);
  }
}

export function formatExpiryRelative(iso: string | undefined | null): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const diffSec = Math.round((d.getTime() - Date.now()) / 1000);
  if (diffSec > 0 && diffSec < 45) return "soon";
  return formatRelativeTime(iso);
}

export function formatAuditDetail(detail: string | undefined | null): string {
  const trimmed = detail?.trim();
  if (!trimmed) return "—";

  let out = trimmed;
  out = out.replace(/\bcleanup_mirrors=true\b/gi, "Removed member mirrors");
  out = out.replace(/\bcleanup_mirrors=false\b/gi, "Kept existing member mirrors");
  out = out.replace(
    /\bsource=([^/\s]+)\/[^\s]+/gi,
    (_, user: string) => `Shared from ${user}'s collection`,
  );
  return out;
}

export function detectBrowserTimezone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

export function formatHours(hours: number | null | undefined): string {
  if (hours == null || !Number.isFinite(hours) || hours <= 0) return "0h";
  if (hours < 1) {
    const mins = Math.max(1, Math.round(hours * 60));
    if (mins >= 60) return "1h";
    return `${mins}m`;
  }
  if (hours >= 100) return `${Math.round(hours)}h`;
  return `${hours.toFixed(1).replace(/\.0$/, "")}h`;
}

export function formatGB(gb: number | null | undefined): string {
  if (gb == null || !Number.isFinite(gb) || gb <= 0) return "0 GB";
  if (gb < 0.1) return `${Math.max(1, Math.round(gb * 1024))} MB`;
  if (gb < 10) return `${gb.toFixed(2)} GB`;
  if (gb < 100) return `${gb.toFixed(1)} GB`;
  return `${Math.round(gb)} GB`;
}

export function formatMB(mb: number | null | undefined): string {
  if (mb == null || !Number.isFinite(mb) || mb <= 0) return "—";
  if (mb >= 1024) return `${(mb / 1024).toFixed(2)} GB`;
  if (mb < 10) return `${mb.toFixed(1)} MB`;
  return `${Math.round(mb)} MB`;
}

export function formatMbps(mbps: number | null | undefined): string {
  if (mbps == null || !Number.isFinite(mbps) || mbps <= 0) return "—";
  if (mbps < 10) return `${mbps.toFixed(1)} Mbps`;
  return `${Math.round(mbps)} Mbps`;
}

export function formatShortDate(yyyyMmDd: string | undefined | null): string {
  if (!yyyyMmDd) return "—";
  const m = yyyyMmDd.match(/^(\d{4})-(\d{2})-(\d{2})/);
  if (!m) return yyyyMmDd;
  const dt = new Date(Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3]), 12, 0, 0));
  if (Number.isNaN(dt.getTime())) return yyyyMmDd;
  return dt.toLocaleDateString(undefined, {
    month: "short",
    day: "numeric",
    timeZone: "UTC",
  });
}

export function formatDateWindow(startDate: string, endDate: string): string {
  return `${formatShortDate(startDate)} – ${formatShortDate(endDate)}`;
}
