import type { LucideIcon } from "lucide-react";

import { cn } from "@/lib/utils";

export interface SegmentedTabItem<T extends string = string> {
  value: T;
  label: string;
  icon?: LucideIcon;
  badge?: number | string;
  badgeVariant?: "default" | "primary" | "warning";
  disabled?: boolean;
}

interface SegmentedTabsProps<T extends string> {
  items: ReadonlyArray<SegmentedTabItem<T>>;
  value: T;
  onValueChange: (next: T) => void;
  ariaLabel?: string;
  className?: string;
  /**
   * "md" (default): prominent full-width page-level tab bar with high-contrast
   * active accent bar + subtle fill so multi-tab pages are immediately unmistakable.
   * "sm": compact pill switcher for secondary filters inside cards.
   */
  size?: "sm" | "md";
}

export function SegmentedTabs<T extends string>({
  items,
  value,
  onValueChange,
  ariaLabel,
  className,
  size = "md",
}: SegmentedTabsProps<T>) {
  if (size === "sm") {
    return (
      <div
        role="tablist"
        aria-label={ariaLabel}
        className={cn(
          "border-border bg-card/85 inline-flex max-w-full flex-wrap items-center gap-1 rounded-xl border p-1 shadow-2xs",
          className,
        )}
      >
        {items.map((item) => {
          const active = item.value === value;
          const Icon = item.icon;
          const showBadge =
            item.badge !== undefined &&
            item.badge !== "" &&
            (typeof item.badge !== "number" || item.badge > 0);
          return (
            <button
              key={item.value}
              type="button"
              role="tab"
              aria-selected={active}
              disabled={item.disabled}
              onClick={() => onValueChange(item.value)}
              className={cn(
                "focus-visible:ring-ring inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium transition-all outline-none focus-visible:ring-2 disabled:pointer-events-none disabled:opacity-45",
                active
                  ? "bg-primary text-primary-foreground font-semibold shadow-xs"
                  : "text-foreground/75 hover:bg-accent hover:text-foreground",
              )}
            >
              {Icon && (
                <Icon
                  className={cn(
                    "h-3.5 w-3.5 shrink-0",
                    active ? "text-primary-foreground" : "text-muted-foreground",
                  )}
                />
              )}
              <span className="truncate">{item.label}</span>
              {showBadge && (
                <span
                  className={cn(
                    "rounded-full px-1.5 py-px text-[0.65rem] font-semibold tabular-nums",
                    active
                      ? "bg-primary-foreground/20 text-primary-foreground"
                      : item.badgeVariant === "primary"
                        ? "bg-primary text-primary-foreground"
                        : item.badgeVariant === "warning"
                          ? "bg-warning/20 text-warning-label"
                          : "bg-secondary text-foreground",
                  )}
                >
                  {item.badge}
                </span>
              )}
            </button>
          );
        })}
      </div>
    );
  }

  return (
    <div
      role="tablist"
      aria-label={ariaLabel}
      className={cn(
        "border-border/90 flex w-full flex-wrap items-center gap-1.5 border-b pb-0.5",
        className,
      )}
    >
      {items.map((item) => {
        const active = item.value === value;
        const Icon = item.icon;
        const showBadge =
          item.badge !== undefined &&
          item.badge !== "" &&
          (typeof item.badge !== "number" || item.badge > 0);
        return (
          <button
            key={item.value}
            type="button"
            role="tab"
            aria-selected={active}
            disabled={item.disabled}
            onClick={() => onValueChange(item.value)}
            className={cn(
              "focus-visible:ring-ring relative inline-flex items-center gap-2 rounded-t-xl px-4 py-2.5 text-sm transition-all outline-none focus-visible:ring-2 disabled:pointer-events-none disabled:opacity-45",
              active
                ? "bg-primary/14 text-foreground font-semibold"
                : "text-foreground/75 hover:bg-accent/65 hover:text-foreground font-medium",
            )}
          >
            {Icon && (
              <Icon
                className={cn(
                  "h-4 w-4 shrink-0",
                  active ? "text-primary" : "text-muted-foreground",
                )}
              />
            )}
            <span className="truncate">{item.label}</span>
            {showBadge && (
              <span
                className={cn(
                  "rounded-full px-2 py-0.5 text-[0.7rem] font-semibold tabular-nums",
                  item.badgeVariant === "primary"
                    ? "bg-primary text-primary-foreground"
                    : item.badgeVariant === "warning"
                      ? "bg-warning/20 text-warning-label"
                      : active
                        ? "bg-primary text-primary-foreground"
                        : "bg-secondary text-foreground",
                )}
              >
                {item.badge}
              </span>
            )}
            {active && (
              <span
                aria-hidden="true"
                className="bg-primary absolute right-1.5 bottom-[-3px] left-1.5 h-[3px] rounded-full"
              />
            )}
          </button>
        );
      })}
    </div>
  );
}
