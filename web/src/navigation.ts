import type { TerminologyTerms } from "@/types";
import { SILO_FARM_TERMS } from "@/lib/terminology";

export type ManagerSection =
  | "overview"
  | "members"
  | "passes"
  | "time-controls"
  | "insights"
  | "collections"
  | "home"
  | "invites"
  | "requests"
  | "webhooks";

export type TopLevelManagerNav = "home" | "requests" | "family" | "settings";

export type FamilySubSection = "members" | "time-controls" | "passes" | "invites";

export type SettingsSubSection = "collections" | "home" | "insights" | "webhooks";

export type NavView =
  | { surface: "owner"; section: "bins" | "audit" }
  | { surface: "manager"; binId: string; section: ManagerSection }
  | { surface: "member" };

export function managerNavGroup(section: ManagerSection): TopLevelManagerNav {
  switch (section) {
    case "overview":
      return "home";
    case "requests":
      return "requests";
    case "members":
    case "time-controls":
    case "passes":
    case "invites":
      return "family";
    case "collections":
    case "home":
    case "insights":
    case "webhooks":
      return "settings";
  }
}

export function isFamilySection(section: ManagerSection): section is FamilySubSection {
  return (
    section === "members" ||
    section === "time-controls" ||
    section === "passes" ||
    section === "invites"
  );
}

export function isSettingsSection(section: ManagerSection): section is SettingsSubSection {
  return (
    section === "collections" ||
    section === "home" ||
    section === "insights" ||
    section === "webhooks"
  );
}

export function navViewTitle(
  view: NavView,
  binName?: string,
  terms: TerminologyTerms = SILO_FARM_TERMS,
): string {
  if (view.surface === "owner") {
    return view.section === "audit" ? "Delegated Audit" : terms.group_plural;
  }
  if (view.surface === "member") {
    return binName || `My ${terms.group_singular}`;
  }
  switch (view.section) {
    case "overview":
      return binName ? `${binName} · Home` : "Home";
    case "requests":
      return terms.approval_inbox;
    case "members":
      return "Members · People";
    case "time-controls":
      return `Members · ${terms.schedules}`;
    case "passes":
      return `Members · ${terms.pass_plural}`;
    case "invites":
      return "Members · Invites & Setup";
    case "collections":
      return `Settings · ${terms.collection_plural}`;
    case "home":
      return "Settings · Home Screen";
    case "insights":
      return `Settings · ${terms.insights}`;
    case "webhooks":
      return `Settings · ${terms.broadcast} & Webhooks`;
  }
}

export function serializeHash(view: NavView): string {
  if (view.surface === "owner") {
    return `#/owner/${view.section}`;
  }
  if (view.surface === "member") {
    return "#/my-bin";
  }
  return `#/bin/${encodeURIComponent(view.binId)}/${view.section}`;
}

export function parseHash(hash: string): NavView | null {
  const clean = hash.replace(/^#\/?/, "").trim();
  if (!clean) return null;
  const parts = clean.split("/");
  if (parts[0] === "owner") {
    const sec = parts[1] === "audit" ? "audit" : "bins";
    return { surface: "owner", section: sec };
  }
  if (parts[0] === "my-bin") {
    return { surface: "member" };
  }
  if (parts[0] === "bin" && parts[1]) {
    let binId: string;
    try {
      binId = decodeURIComponent(parts[1]);
    } catch {
      return null;
    }
    const raw = parts[2];
    const section: ManagerSection =
      raw === "members" ||
      raw === "passes" ||
      raw === "time-controls" ||
      raw === "insights" ||
      raw === "collections" ||
      raw === "home" ||
      raw === "invites" ||
      raw === "requests" ||
      raw === "webhooks"
        ? raw
        : raw === "time"
          ? "time-controls"
          : raw === "family"
            ? "members"
            : raw === "settings"
              ? "collections"
              : "overview";
    return { surface: "manager", binId, section };
  }
  return null;
}
