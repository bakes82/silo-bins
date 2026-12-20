import type { HomeProfileScope, BinMemberProfileOption } from "@/types";

export function formatProfileShortLabel(
  profile: Pick<BinMemberProfileOption, "user_id" | "username" | "profile_id" | "profile_name">,
): string {
  const username = profile.username?.trim() || `User #${profile.user_id}`;
  const profileName = profile.profile_name?.trim() || profile.profile_id || "Primary";
  return `${username} / ${profileName}`;
}

export function formatProfileOptionLabel(profile: BinMemberProfileOption): string {
  const base = formatProfileShortLabel(profile);
  const meta: string[] = [];
  if (profile.max_content_rating?.trim()) {
    meta.push(profile.max_content_rating.trim());
  } else if (profile.max_advisory_age != null && profile.max_advisory_age > 0) {
    meta.push(`Age ≤ ${profile.max_advisory_age}`);
  } else if (profile.is_child) {
    meta.push("Restricted");
  } else if (profile.is_primary) {
    meta.push("Primary");
  }
  return meta.length > 0 ? `${base} (${meta.join(", ")})` : base;
}

export function isProfileCappedOrChild(profile: BinMemberProfileOption): boolean {
  return (
    profile.is_child ||
    Boolean(profile.max_content_rating?.trim()) ||
    (profile.max_advisory_age != null && profile.max_advisory_age > 0)
  );
}

export function formatHomeProfileScopeLabel(scope?: HomeProfileScope): string {
  switch (scope) {
    case "all":
      return "All Profiles";
    case "child":
      return "Restricted / Capped Profiles Only";
    case "adult":
      return "Unrestricted Profiles Only";
    default:
      return "Primary Profile Only";
  }
}

export function formatHomeProfileScopeShort(scope?: HomeProfileScope): string {
  switch (scope) {
    case "all":
      return "All Profiles";
    case "child":
      return "Restricted / Capped";
    case "adult":
      return "Unrestricted";
    default:
      return "Primary Only";
  }
}
