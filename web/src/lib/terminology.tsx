import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";

import type {
  ResolvedTerminology,
  TerminologyBasePreset,
  TerminologyPreset,
  TerminologyTerms,
} from "@/types";

export const SILO_FARM_TERMS: TerminologyTerms = {
  group_singular: "Bin",
  group_plural: "Bins",
  subgroup_singular: "Bay",
  subgroup_plural: "Bays",
  manager_role: "Bin Steward",
  helper_role: "Bin Helper",
  schedules: "Gate Hours",
  schedule_closed: "Gate Closed",
  date_exception: "Open-Gate Exception",
  pass_singular: "Gate Pass",
  pass_plural: "Gate Passes",
  group_watch_pass: "Group Gate Pass",
  guest_pass: "Guest Pass",
  time_bank: "Time Reserve",
  reward: "Reward",
  collection_singular: "Crate",
  collection_plural: "Crates",
  new_arrivals: "Fresh Harvest",
  insights: "Almanac",
  activity_feed: "Bin Ledger",
  broadcast: "Town Crier",
  capacity: "Flow Ceiling",
  approval_inbox: "Dispatch Queue",
};

export const GENERIC_TERMS: TerminologyTerms = {
  group_singular: "Bin",
  group_plural: "Bins",
  subgroup_singular: "Sub-Bin",
  subgroup_plural: "Sub-Bins",
  manager_role: "Bin Manager",
  helper_role: "Bin Helper",
  schedules: "Schedules & Limits",
  schedule_closed: "Quiet Hours",
  date_exception: "Date Exception",
  pass_singular: "Temporary Pass",
  pass_plural: "Temporary Passes",
  group_watch_pass: "Group Watch Pass",
  guest_pass: "Guest Pass",
  time_bank: "Time Bank",
  reward: "Reward",
  collection_singular: "Shared Collection",
  collection_plural: "Shared Collections",
  new_arrivals: "New This Week",
  insights: "Insights",
  activity_feed: "Bin Activity",
  broadcast: "Broadcast",
  capacity: "Stream Pool",
  approval_inbox: "Approval Inbox",
};

export const DEFAULT_RESOLVED_TERMINOLOGY: ResolvedTerminology = {
  preset: "silo_farm",
  base_preset: "silo_farm",
  terms: SILO_FARM_TERMS,
};

export function resolveTermsLocally(
  preset: TerminologyPreset,
  basePreset: TerminologyBasePreset,
  custom?: Partial<TerminologyTerms> | null,
): TerminologyTerms {
  const effectiveBase: TerminologyBasePreset =
    preset === "generic" ? "generic" : preset === "silo_farm" ? "silo_farm" : basePreset;
  const base = effectiveBase === "generic" ? GENERIC_TERMS : SILO_FARM_TERMS;
  if (preset !== "custom" || !custom) {
    return base;
  }
  const merged: TerminologyTerms = { ...base };
  (Object.keys(base) as Array<keyof TerminologyTerms>).forEach((key) => {
    const raw = custom[key];
    if (typeof raw === "string") {
      const cleaned = raw.trim();
      if (cleaned.length > 0) {
        merged[key] = cleaned;
      }
    }
  });
  return merged;
}

function normalizeResolved(resolved?: ResolvedTerminology | null): ResolvedTerminology {
  if (!resolved) return DEFAULT_RESOLVED_TERMINOLOGY;
  const preset: TerminologyPreset =
    resolved.preset === "generic" || resolved.preset === "custom" ? resolved.preset : "silo_farm";
  const basePreset: TerminologyBasePreset =
    resolved.base_preset === "generic" ? "generic" : "silo_farm";
  const fallback = basePreset === "generic" ? GENERIC_TERMS : SILO_FARM_TERMS;
  const mergedTerms: TerminologyTerms = { ...fallback };
  if (resolved.terms) {
    (Object.keys(fallback) as Array<keyof TerminologyTerms>).forEach((key) => {
      const val = resolved.terms[key];
      if (typeof val === "string" && val.trim().length > 0) {
        mergedTerms[key] = val.trim();
      }
    });
  }
  return {
    preset,
    base_preset: basePreset,
    terms: mergedTerms,
    updated_at: resolved.updated_at ?? null,
    updated_by: resolved.updated_by ?? "",
  };
}

export interface TerminologyContextValue {
  preset: TerminologyPreset;
  basePreset: TerminologyBasePreset;
  terms: TerminologyTerms;
  updatedAt?: string | null;
  updatedBy?: string;
  setResolvedTerminology: (next: ResolvedTerminology) => void;
}

const TerminologyContext = createContext<TerminologyContextValue>({
  preset: "silo_farm",
  basePreset: "silo_farm",
  terms: SILO_FARM_TERMS,
  setResolvedTerminology: () => {},
});

interface TerminologyProviderProps {
  initial?: ResolvedTerminology | null;
  children: ReactNode;
}

export function TerminologyProvider({ initial, children }: TerminologyProviderProps) {
  const [resolved, setResolved] = useState<ResolvedTerminology>(() => normalizeResolved(initial));

  useEffect(() => {
    if (initial) {
      setResolved(normalizeResolved(initial));
    }
  }, [initial]);

  const setResolvedTerminology = useCallback((next: ResolvedTerminology) => {
    setResolved(normalizeResolved(next));
  }, []);

  const value = useMemo<TerminologyContextValue>(
    () => ({
      preset: resolved.preset,
      basePreset: resolved.base_preset,
      terms: resolved.terms,
      updatedAt: resolved.updated_at,
      updatedBy: resolved.updated_by,
      setResolvedTerminology,
    }),
    [resolved, setResolvedTerminology],
  );

  return <TerminologyContext.Provider value={value}>{children}</TerminologyContext.Provider>;
}

export function useTerms(): TerminologyContextValue {
  return useContext(TerminologyContext);
}
