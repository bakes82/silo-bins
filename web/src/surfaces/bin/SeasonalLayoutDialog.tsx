import {
  ArrowDown,
  ArrowUp,
  CalendarRange,
  Copy,
  Eye,
  EyeOff,
  FolderHeart,
  Plus,
  Sparkles,
  Trash2,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage } from "@/api";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { detectBrowserTimezone, todayDateInTimezone } from "@/lib/format";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import type {
  HomeRowConfig,
  ProfileSectionSetting,
  ScheduledHomeLayout,
  ScheduledHomeLayoutInput,
  SharedCollection,
} from "@/types";

interface SeasonalLayoutDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  binId: string;
  editing: ScheduledHomeLayout | null;
  defaultRows: HomeRowConfig[];
  binCollections: SharedCollection[];
  serverSections: ProfileSectionSetting[];
  onSaved: () => Promise<void> | void;
}

function defaultStartEndDates(): { start: string; end: string } {
  const tz = detectBrowserTimezone();
  const start = todayDateInTimezone(tz);
  const pad = (n: number) => String(n).padStart(2, "0");
  const match = start.match(/^(\d{4})-(\d{2})-(\d{2})$/);
  if (!match) {
    const now = new Date();
    const endDt = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 14);
    return {
      start: `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`,
      end: `${endDt.getFullYear()}-${pad(endDt.getMonth() + 1)}-${pad(endDt.getDate())}`,
    };
  }
  const year = Number(match[1]);
  const month = Number(match[2]);
  const day = Number(match[3]);
  const endDt = new Date(year, month - 1, day + 14);
  return {
    start,
    end: `${endDt.getFullYear()}-${pad(endDt.getMonth() + 1)}-${pad(endDt.getDate())}`,
  };
}

export function SeasonalLayoutDialog({
  open,
  onOpenChange,
  binId,
  editing,
  defaultRows,
  binCollections,
  serverSections,
  onSaved,
}: SeasonalLayoutDialogProps) {
  const { terms } = useTerms();
  const [name, setName] = useState("");
  const [startDate, setStartDate] = useState("");
  const [endDate, setEndDate] = useState("");
  const [timezone, setTimezone] = useState(detectBrowserTimezone);
  const [enabled, setEnabled] = useState(true);
  const [autoPush, setAutoPush] = useState(true);
  const [rows, setRows] = useState<HomeRowConfig[]>([]);

  const [pickCollectionId, setPickCollectionId] = useState("");
  const [pickSectionId, setPickSectionId] = useState("");
  const [saving, setSaving] = useState(false);
  const prevOpenRef = useRef(false);
  const prevEditIdRef = useRef<string | null>(null);

  useEffect(() => {
    const wasOpen = prevOpenRef.current;
    const prevEditId = prevEditIdRef.current;
    const currentEditId = editing?.id ?? null;
    prevOpenRef.current = open;
    prevEditIdRef.current = open ? currentEditId : null;

    if (!open) return;
    if (wasOpen && prevEditId === currentEditId) return;

    if (editing) {
      setName(editing.name);
      setStartDate(editing.start_date);
      setEndDate(editing.end_date);
      setTimezone(editing.timezone || detectBrowserTimezone());
      setEnabled(editing.enabled);
      setAutoPush(editing.auto_push);
      setRows(
        [...(editing.rows ?? [])]
          .sort((a, b) => a.position - b.position)
          .map((r, i) => ({ ...r, position: i })),
      );
    } else {
      const { start, end } = defaultStartEndDates();
      setName("");
      setStartDate(start);
      setEndDate(end);
      setTimezone(detectBrowserTimezone());
      setEnabled(true);
      setAutoPush(true);
      setRows(defaultRows.map((r, i) => ({ ...r, position: i })));
    }
    setPickCollectionId("");
    setPickSectionId("");
  }, [open, editing, defaultRows]);

  const availableCollections = useMemo(
    () =>
      binCollections.filter(
        (c) => !rows.some((r) => r.kind === "bin_collection" && r.bin_collection_id === c.id),
      ),
    [binCollections, rows],
  );

  const availableSections = useMemo(
    () =>
      serverSections.filter(
        (s) =>
          !rows.some(
            (r) =>
              r.kind !== "bin_collection" &&
              (r.section_id === s.id ||
                r.id === s.id ||
                r.section_id === s.section_type ||
                r.id === s.section_type),
          ),
      ),
    [serverSections, rows],
  );

  useEffect(() => {
    if (pickCollectionId && !availableCollections.some((c) => c.id === pickCollectionId)) {
      setPickCollectionId("");
    }
  }, [pickCollectionId, availableCollections]);

  useEffect(() => {
    if (pickSectionId && !availableSections.some((s) => s.id === pickSectionId)) {
      setPickSectionId("");
    }
  }, [pickSectionId, availableSections]);

  function moveRow(index: number, delta: -1 | 1) {
    const target = index + delta;
    if (target < 0 || target >= rows.length) return;
    setRows((prev) => {
      const next = [...prev];
      const [item] = next.splice(index, 1);
      next.splice(target, 0, item);
      return next.map((r, i) => ({ ...r, position: i }));
    });
  }

  function toggleRowVisible(index: number) {
    setRows((prev) => prev.map((r, i) => (i === index ? { ...r, visible: !r.visible } : r)));
  }

  function removeRow(index: number) {
    setRows((prev) =>
      prev.filter((_, i) => i !== index).map((r, i) => ({ ...r, position: i })),
    );
  }

  function handlePinCollection() {
    const col = availableCollections.find((c) => c.id === pickCollectionId);
    if (!col) return;
    setRows((prev) => [
      ...prev,
      {
        id: `bin-col-${col.id}`,
        title: col.title,
        kind: "bin_collection",
        bin_collection_id: col.id,
        visible: true,
        position: prev.length,
      },
    ]);
    setPickCollectionId("");
  }

  function handleAddSection() {
    const sec = availableSections.find((s) => s.id === pickSectionId);
    if (!sec) return;
    setRows((prev) => [
      ...prev,
      {
        id: sec.id,
        title: sec.title || sec.default_title || sec.section_type,
        kind: "section",
        section_id: sec.id,
        visible: true,
        position: prev.length,
      },
    ]);
    setPickSectionId("");
  }

  function handleCopyDefaultLayout() {
    setRows(defaultRows.map((r, i) => ({ ...r, position: i })));
    toast.info("Loaded rows from Current Default Home Screen.");
  }

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    const cleanName = name.trim();
    if (!cleanName) {
      toast.error("Enter a name for this scheduled layout.");
      return;
    }
    if (!startDate || !endDate) {
      toast.error("Select both a start date and an end date.");
      return;
    }
    if (endDate < startDate) {
      toast.error("End date must be on or after the start date.");
      return;
    }
    if (rows.length === 0) {
      toast.error("Add at least one Home row to this scheduled layout.");
      return;
    }

    const payload: ScheduledHomeLayoutInput = {
      name: cleanName,
      start_date: startDate,
      end_date: endDate,
      timezone: timezone.trim() || "UTC",
      enabled,
      auto_push: autoPush,
      rows: rows.map((r, i) => ({ ...r, position: i })),
    };

    setSaving(true);
    try {
      if (editing) {
        await api.updateScheduledHomeLayout(binId, editing.id, payload);
        toast.success(`Updated scheduled layout "${cleanName}".`);
      } else {
        await api.createScheduledHomeLayout(binId, payload);
        toast.success(`Created scheduled layout "${cleanName}".`);
      }
      onOpenChange(false);
      await onSaved();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to save scheduled layout."));
    } finally {
      setSaving(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <CalendarRange className="text-primary h-5 w-5 shrink-0" />
            {editing ? `Edit Scheduled Layout — ${editing.name}` : "New Scheduled Layout"}
          </DialogTitle>
          <DialogDescription>
            Automatically swap your Bin&apos;s Home screen during a chosen date range, then revert
            cleanly to your Default Home Screen when the window ends.
          </DialogDescription>
        </DialogHeader>

        <form onSubmit={handleSubmit} className="flex flex-col gap-5">
          {/* Name & Dates */}
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="flex flex-col gap-1.5 sm:col-span-2">
              <Label htmlFor="seasonal-name">Layout Name</Label>
              <Input
                id="seasonal-name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="e.g. Weekend Watch Party, Sci-Fi Spotlight, Holiday Picks"
                required
              />
            </div>

            <div className="flex flex-col gap-1.5">
              <Label htmlFor="seasonal-start">Start Date</Label>
              <Input
                id="seasonal-start"
                type="date"
                value={startDate}
                onChange={(e) => setStartDate(e.target.value)}
                required
              />
            </div>

            <div className="flex flex-col gap-1.5">
              <Label htmlFor="seasonal-end">End Date</Label>
              <Input
                id="seasonal-end"
                type="date"
                value={endDate}
                onChange={(e) => setEndDate(e.target.value)}
                required
              />
            </div>

            <div className="flex flex-col gap-1.5 sm:col-span-2">
              <Label htmlFor="seasonal-tz">Timezone</Label>
              <Input
                id="seasonal-tz"
                value={timezone}
                onChange={(e) => setTimezone(e.target.value)}
                placeholder="America/New_York or UTC"
              />
            </div>
          </div>

          {/* Switches — LEFT aligned */}
          <div className="border-border bg-surface/50 grid gap-3 rounded-xl border p-3.5 sm:grid-cols-2">
            <div className="flex items-start gap-2.5">
              <Switch
                id="seasonal-enabled"
                checked={enabled}
                onCheckedChange={setEnabled}
                className="mt-0.5 shrink-0"
              />
              <div>
                <Label htmlFor="seasonal-enabled" className="cursor-pointer text-xs font-semibold">
                  Enabled
                </Label>
                <p className="text-muted-foreground text-[0.7rem]">
                  Automatically activate when the date window begins.
                </p>
              </div>
            </div>

            <div className="flex items-start gap-2.5">
              <Switch
                id="seasonal-autopush"
                checked={autoPush}
                onCheckedChange={setAutoPush}
                className="mt-0.5 shrink-0"
              />
              <div>
                <Label htmlFor="seasonal-autopush" className="cursor-pointer text-xs font-semibold">
                  Auto-push to members on swap
                </Label>
                <p className="text-muted-foreground text-[0.7rem]">
                  Push this layout to all Bin members automatically on activation &amp; restore.
                </p>
              </div>
            </div>
          </div>

          {/* Row Editor */}
          <div className="border-border bg-surface/40 flex flex-col gap-3 rounded-xl border p-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <div className="text-xs font-semibold">Scheduled Home Screen Rows</div>
                <p className="text-muted-foreground text-[0.7rem]">
                  Pin {terms.collection_plural.toLowerCase()} at the top and reorder or hide
                  sections for this schedule.
                </p>
              </div>
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={defaultRows.length === 0}
                onClick={handleCopyDefaultLayout}
              >
                <Copy className="h-3.5 w-3.5" />
                Start from Current Default Layout
              </Button>
            </div>

            {/* Add Row Pickers — strictly flex flex-col gap-1.5 */}
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="seasonal-pick-col" className="text-xs">
                  Pin {terms.collection_singular}
                </Label>
                <div className="flex gap-1.5">
                  <Select
                    value={pickCollectionId}
                    onValueChange={setPickCollectionId}
                    disabled={availableCollections.length === 0}
                  >
                    <SelectTrigger id="seasonal-pick-col" className="flex-1">
                      <SelectValue
                        placeholder={
                          binCollections.length === 0
                            ? `No ${terms.collection_plural.toLowerCase()}`
                            : availableCollections.length === 0
                              ? "All placed"
                              : `Choose ${terms.collection_singular.toLowerCase()}...`
                        }
                      />
                    </SelectTrigger>
                    <SelectContent>
                      {availableCollections.map((c) => (
                        <SelectItem key={c.id} value={c.id}>
                          {c.title}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                  <Button
                    type="button"
                    size="sm"
                    variant="secondary"
                    disabled={!pickCollectionId || availableCollections.length === 0}
                    onClick={handlePinCollection}
                  >
                    <Plus className="h-3.5 w-3.5" />
                    Pin
                  </Button>
                </div>
              </div>

              <div className="flex flex-col gap-1.5">
                <Label htmlFor="seasonal-pick-sec" className="text-xs">
                  Add Server Section
                </Label>
                <div className="flex gap-1.5">
                  <Select
                    value={pickSectionId}
                    onValueChange={setPickSectionId}
                    disabled={availableSections.length === 0}
                  >
                    <SelectTrigger id="seasonal-pick-sec" className="flex-1">
                      <SelectValue
                        placeholder={
                          serverSections.length === 0
                            ? "No sections"
                            : availableSections.length === 0
                              ? "All placed"
                              : "Choose section..."
                        }
                      />
                    </SelectTrigger>
                    <SelectContent>
                      {availableSections.map((s) => (
                        <SelectItem key={s.id} value={s.id}>
                          {s.title || s.default_title || s.section_type}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                  <Button
                    type="button"
                    size="sm"
                    variant="secondary"
                    disabled={!pickSectionId || availableSections.length === 0}
                    onClick={handleAddSection}
                  >
                    <Plus className="h-3.5 w-3.5" />
                    Add
                  </Button>
                </div>
              </div>
            </div>

            {rows.length === 0 ? (
              <div className="border-border/60 bg-background/50 text-muted-foreground rounded-lg border border-dashed px-4 py-6 text-center text-xs">
                No rows added yet. Pin a {terms.collection_singular.toLowerCase()}, add a server
                section, or click <strong>Start from Current Default Layout</strong>.
              </div>
            ) : (
              <div className="max-h-64 space-y-1.5 overflow-y-auto overlay-scroll pe-1">
                {rows.map((row, idx) => {
                  const isCollection = row.kind === "bin_collection";
                  return (
                    <div
                      key={`${row.kind}:${row.id}:${idx}`}
                      className={cn(
                        "flex flex-wrap items-center justify-between gap-2 rounded-lg border px-3 py-2",
                        row.visible
                          ? "border-border bg-background/70"
                          : "border-border/50 bg-background/30 opacity-65",
                      )}
                    >
                      <div className="flex min-w-0 items-center gap-2">
                        <span className="bg-secondary text-muted-foreground flex h-5 w-5 shrink-0 items-center justify-center rounded text-[0.68rem] font-semibold tabular-nums">
                          {idx + 1}
                        </span>
                        <span className="truncate text-xs font-semibold">{row.title}</span>
                        <Badge
                          variant={isCollection ? "info" : "secondary"}
                          className="px-1.5 py-0 text-[0.625rem]"
                        >
                          {isCollection ? (
                            <>
                              <FolderHeart className="h-2.5 w-2.5" />
                              {terms.collection_singular}
                            </>
                          ) : (
                            "Section"
                          )}
                        </Badge>
                        {!row.visible && (
                          <Badge variant="outline" className="px-1.5 py-0 text-[0.625rem]">
                            Hidden
                          </Badge>
                        )}
                      </div>

                      <div className="flex items-center gap-1">
                        <Button
                          type="button"
                          size="icon-sm"
                          variant="outline"
                          aria-label={`Move ${row.title} up`}
                          disabled={idx === 0}
                          onClick={() => moveRow(idx, -1)}
                        >
                          <ArrowUp className="h-3 w-3" />
                        </Button>
                        <Button
                          type="button"
                          size="icon-sm"
                          variant="outline"
                          aria-label={`Move ${row.title} down`}
                          disabled={idx === rows.length - 1}
                          onClick={() => moveRow(idx, 1)}
                        >
                          <ArrowDown className="h-3 w-3" />
                        </Button>
                        <Button
                          type="button"
                          size="icon-sm"
                          variant="outline"
                          aria-label={row.visible ? `Hide ${row.title}` : `Show ${row.title}`}
                          onClick={() => toggleRowVisible(idx)}
                        >
                          {row.visible ? (
                            <EyeOff className="h-3 w-3" />
                          ) : (
                            <Eye className="h-3 w-3" />
                          )}
                        </Button>
                        <Button
                          type="button"
                          size="icon-sm"
                          variant="outline"
                          aria-label={`Remove ${row.title}`}
                          className="text-destructive hover:text-destructive"
                          onClick={() => removeRow(idx)}
                        >
                          <Trash2 className="h-3 w-3" />
                        </Button>
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
          </div>

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={saving}>
              <Sparkles className="h-4 w-4" />
              {saving ? "Saving..." : editing ? "Save Changes" : "Create Scheduled Layout"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
