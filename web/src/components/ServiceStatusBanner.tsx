import { AlertTriangle, Info, Wrench } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { useTerms } from "@/lib/terminology";
import type { HouseholdServiceStatus } from "@/types";

interface ServiceStatusBannerProps {
  status?: HouseholdServiceStatus | null;
}

export function ServiceStatusBanner({ status }: ServiceStatusBannerProps) {
  const { terms } = useTerms();
  if (!status) return null;
  const notices = status.notices ?? [];
  const showDegraded = Boolean(status.controls_degraded && status.degraded_message);

  if (!showDegraded && notices.length === 0) return null;

  return (
    <div className="space-y-2.5" aria-label="Service notices">
      {showDegraded && (
        <div
          role="status"
          className="border-warning/35 bg-warning/10 text-warning-label flex items-start gap-2.5 rounded-xl border px-4 py-3 text-xs"
        >
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
          <div className="min-w-0 space-y-0.5">
            <div className="font-semibold">{terms.group_singular} viewing controls degraded</div>
            <p className="text-muted-foreground">{status.degraded_message}</p>
          </div>
        </div>
      )}

      {notices.map((notice) => {
        const isActive = notice.effective_state === "active";
        return (
          <div
            key={`${notice.id}:${notice.revision}`}
            role="status"
            className={
              isActive
                ? "border-warning/35 bg-warning/10 flex items-start gap-2.5 rounded-xl border px-4 py-3 text-xs"
                : "border-info/30 bg-info/8 flex items-start gap-2.5 rounded-xl border px-4 py-3 text-xs"
            }
          >
            {isActive ? (
              <Wrench className="text-warning-label mt-0.5 h-4 w-4 shrink-0" />
            ) : (
              <Info className="text-info-label mt-0.5 h-4 w-4 shrink-0" />
            )}
            <div className="min-w-0 flex-1 space-y-1">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-foreground font-semibold">{notice.title}</span>
                <Badge
                  variant={isActive ? "warning" : "info"}
                  className="px-1.5 py-0 text-[0.65rem]"
                >
                  {isActive ? "In progress" : "Upcoming maintenance"}
                </Badge>
                <span className="text-muted-foreground text-[0.7rem]">{notice.window_label}</span>
              </div>
              <p className="text-muted-foreground leading-relaxed">{notice.message}</p>
            </div>
          </div>
        );
      })}
    </div>
  );
}
