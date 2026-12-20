// Content rating evaluation mirrored from Silo Core's internal/access/rating.go
// so pre-preview UI guardrails match Silo Core across US and international ladders.

const MAX_RATING_AGE = 21;

const RATING_LADDER: ReadonlyArray<{ system: string; ages: Record<string, number> }> = [
  { system: "mpaa", ages: { G: 0, PG: 8, PG13: 13, R: 17, NC17: 18 } },
  {
    system: "us-tv",
    ages: { TVY: 0, TVG: 0, TVY7: 7, TVY7FV: 7, TVPG: 8, TV14: 14, TVMA: 17 },
  },
  {
    system: "bbfc",
    ages: { U: 0, UC: 0, PG: 8, "12": 12, "12A": 12, "15": 15, "18": 18, R18: 18 },
  },
  {
    system: "fsk",
    ages: {
      "0": 0,
      FSK0: 0,
      "6": 6,
      FSK6: 6,
      "12": 12,
      FSK12: 12,
      "16": 16,
      FSK16: 16,
      "18": 18,
      FSK18: 18,
    },
  },
  {
    system: "cnc",
    ages: { TOUSPUBLICS: 0, TP: 0, U: 0, "10": 10, "12": 12, "16": 16, "18": 18 },
  },
  {
    system: "acb",
    ages: {
      G: 0,
      PG: 8,
      M: 15,
      MA15: 15,
      "MA15+": 15,
      R18: 18,
      "R18+": 18,
      X18: 18,
      "X18+": 18,
    },
  },
  {
    system: "kijkwijzer",
    ages: { AL: 0, "6": 6, "9": 9, "12": 12, "14": 14, "16": 16, "18": 18 },
  },
  {
    system: "eirin",
    ages: { G: 0, PG12: 12, R15: 15, "R15+": 15, "R18+": 18 },
  },
  {
    system: "icaa",
    ages: { APTA: 0, TP: 0, "7": 7, "12": 12, "16": 16, "18": 18, X: 18 },
  },
  {
    system: "djctq",
    ages: { L: 0, "10": 10, "12": 12, "14": 14, "16": 16, "18": 18 },
  },
  {
    system: "igac",
    ages: { M3: 3, M6: 6, M12: 12, M14: 14, M16: 16, M18: 18 },
  },
  {
    system: "cbfc",
    ages: {
      U: 0,
      UA: 12,
      UA7: 7,
      "UA7+": 7,
      UA13: 13,
      "UA13+": 13,
      UA16: 16,
      "UA16+": 16,
    },
  },
  { system: "incaa", ages: { ATP: 0, SAM13: 13, SAM16: 16, SAM18: 18 } },
  { system: "rtc", ages: { AA: 0, B15: 15 } },
  { system: "kmrb", ages: { ALL: 0 } },
];

const UNRATED_TOKENS = new Set([
  "NR",
  "UR",
  "NA",
  "NONE",
  "UNRATED",
  "UNKNOWN",
  "NOTRATED",
  "NOTYETRATED",
]);

const COUNTRY_SYSTEMS: Record<string, string[]> = {
  US: ["mpaa", "us-tv"],
  USA: ["mpaa", "us-tv"],
  GB: ["bbfc"],
  GBR: ["bbfc"],
  UK: ["bbfc"],
  DE: ["fsk"],
  DEU: ["fsk"],
  GER: ["fsk"],
  FR: ["cnc"],
  FRA: ["cnc"],
  AU: ["acb"],
  AUS: ["acb"],
  NL: ["kijkwijzer"],
  NLD: ["kijkwijzer"],
  JP: ["eirin"],
  JPN: ["eirin"],
  ES: ["icaa"],
  ESP: ["icaa"],
  BR: ["djctq"],
  BRA: ["djctq"],
  PT: ["igac"],
  PRT: ["igac"],
  IN: ["cbfc"],
  IND: ["cbfc"],
  AR: ["incaa"],
  ARG: ["incaa"],
  MX: ["rtc"],
  MEX: ["rtc"],
  KR: ["kmrb"],
  KOR: ["kmrb"],
};

const DASHED_RATING_PREFIXES = new Set(["TV", "PG", "NC"]);
const US_TIER_CEILINGS = [0, 8, 14, 18] as const;

const ratingIndex = new Map<string, { system: string; age: number }>();
const systemIndex = new Map<string, Record<string, number>>();
for (const table of RATING_LADDER) {
  systemIndex.set(table.system, table.ages);
  for (const [token, age] of Object.entries(table.ages)) {
    if (!ratingIndex.has(token)) {
      ratingIndex.set(token, { system: table.system, age });
    }
  }
}

function rankForAge(age: number): 0 | 1 | 2 | 3 {
  if (age <= 0) return 0;
  if (age <= 12) return 1;
  if (age <= 16) return 2;
  return 3;
}

function cutRatedPrefix(upper: string): [string, boolean] {
  if (!upper.startsWith("RATED")) return [upper, false];
  const rest = upper.slice(5);
  if (!rest || (rest[0] >= "A" && rest[0] <= "Z")) return [upper, false];
  return [rest.trim(), true];
}

function canonicalToken(raw: string): string {
  let value = raw.trim().toUpperCase();
  const [rest, cut] = cutRatedPrefix(value);
  if (cut) value = rest;
  return value.replace(/[^A-Z0-9+]/g, "");
}

function bareAge(token: string): number | null {
  const digits = token.replace(/^\+/, "").replace(/\+$/, "");
  if (!/^\d{1,2}$/.test(digits)) return null;
  const age = Number.parseInt(digits, 10);
  return age >= 0 && age <= MAX_RATING_AGE ? age : null;
}

function cutCountryCode(raw: string, sep: string): [string, string] | null {
  const trimmed = raw.trim();
  const idx = trimmed.indexOf(sep);
  if (idx <= 0) return null;
  const code = trimmed.slice(0, idx).trim().toUpperCase();
  if (!/^[A-Z]{2,3}$/.test(code)) return null;
  return [code, trimmed.slice(idx + 1).trim()];
}

function ratingTokens(rest: string): string[] {
  const token = canonicalToken(rest);
  if (!token) return [];
  const [stripped, cut] = cutRatedPrefix(rest.trim().toUpperCase());
  if (!cut) return [token];
  const words = stripped.split(/\s+/).filter(Boolean);
  if (words.length < 2) return [token];
  const first = canonicalToken(words[0]);
  return first && first !== token ? [token, first] : [token];
}

function resolveToken(
  token: string,
  systems: string[] | undefined,
  crossSystem: boolean,
): { system: string; age: number | null } | null {
  if (UNRATED_TOKENS.has(token)) {
    return { system: "unrated", age: null };
  }
  if (systems) {
    for (const sys of systems) {
      const table = systemIndex.get(sys);
      if (table && token in table) {
        return { system: sys, age: table[token] };
      }
    }
  }
  if (crossSystem) {
    const entry = ratingIndex.get(token);
    if (entry) return entry;
  }
  const age = bareAge(token);
  if (age !== null) {
    return { system: "age", age };
  }
  return null;
}

function resolveRating(
  rest: string,
  systems: string[] | undefined,
  crossSystem: boolean,
): { system: string; age: number | null } | null {
  for (const token of ratingTokens(rest)) {
    const res = resolveToken(token, systems, crossSystem);
    if (res) return res;
  }
  return null;
}

function normalizeRating(raw: string): { system: string; age: number | null } | null {
  const colonSplit = cutCountryCode(raw, ":");
  const rest = colonSplit ? colonSplit[1] : raw.trim();
  const systems = colonSplit ? COUNTRY_SYSTEMS[colonSplit[0]] : undefined;
  const primary = resolveRating(rest, systems, true);
  if (primary) return primary;

  const dashSplit = cutCountryCode(raw, "-");
  if (dashSplit) {
    const [code, dashRest] = dashSplit;
    const hasNonAsciiAlphaNum = /[^\x00-\x7F]/.test(dashRest) && /[\p{L}\p{N}]/u.test(dashRest);
    if (!hasNonAsciiAlphaNum && !DASHED_RATING_PREFIXES.has(code)) {
      const dashSystems = COUNTRY_SYSTEMS[code];
      if (dashSystems || code.length === 2) {
        return resolveRating(dashRest, dashSystems, false);
      }
    }
  }
  return null;
}

function ageForCeiling(ceiling: string): number | null {
  const parsed = normalizeRating(ceiling);
  if (!parsed || parsed.age === null) return null;
  if (parsed.system === "mpaa" || parsed.system === "us-tv") {
    return US_TIER_CEILINGS[rankForAge(parsed.age)];
  }
  return parsed.age;
}

/**
 * Returns true if a title with `titleRating` is permitted under a profile's
 * `maxContentRating` ceiling, matching Silo Core's `access.RatingAllowed`.
 */
export function isContentRatingAllowed(
  titleRating?: string | null,
  maxContentRating?: string | null,
): boolean {
  if (!maxContentRating) return true; // "" or null/undefined => no ceiling
  const capAge = ageForCeiling(maxContentRating);
  if (capAge === null) return false;
  const parsedTitle = normalizeRating(titleRating ?? "");
  if (!parsedTitle || parsedTitle.age === null) return false;
  return parsedTitle.age <= capAge;
}

export function profileExceedsRatingCap(
  maxCap?: string | null,
  titleRating?: string | null,
): boolean {
  return !isContentRatingAllowed(titleRating, maxCap);
}
