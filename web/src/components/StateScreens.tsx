import type { LucideIcon } from "lucide-react";
import { AlertTriangle, Boxes, ExternalLink, KeyRound, Loader2, RefreshCw, ShieldAlert } from "lucide-react";
import type { ReactNode } from "react";

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Progress } from "@/components/ui/progress";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";

export function SessionExpiredScreen({ isAdmin }: { isAdmin?: boolean }) {
  const returnHref =
    isAdmin || window.location.pathname.endsWith("/owner") ? "/admin/plugins" : "/";

  return (
    <div className="bg-background relative flex min-h-[100dvh] items-center justify-center p-6">
      <div className="from-primary/8 pointer-events-none fixed inset-x-0 top-0 h-56 bg-gradient-to-b to-transparent blur-3xl" />
      <Card className="relative z-10 w-full max-w-md shadow-xl">
        <CardHeader className="text-center">
          <div className="bg-warning/12 border-warning/25 text-warning-label mx-auto mb-2 flex h-12 w-12 items-center justify-center rounded-xl border">
            <ShieldAlert className="h-6 w-6" />
          </div>
          <CardTitle className="text-xl">Session Expired</CardTitle>
          <CardDescription>
            Your Silo plugin session timed out. Return to Silo and click <strong>Silo Bins</strong>{" "}
            in the sidebar to re-open with a fresh session.
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-2 sm:flex-row sm:justify-center">
          <Button asChild className="w-full sm:w-auto">
            <a href={returnHref}>
              <ExternalLink className="h-4 w-4" />
              Return to Silo
            </a>
          </Button>
          <Button
            variant="outline"
            className="w-full sm:w-auto"
            onClick={() => window.location.reload()}
          >
            <RefreshCw className="h-4 w-4" />
            Retry
          </Button>
        </CardContent>
      </Card>
    </div>
  );
}

export function UnconfiguredScreen({ isAdmin }: { isAdmin: boolean }) {
  const { terms } = useTerms();
  return (
    <div className="py-12">
      <Card className="mx-auto max-w-xl">
        <CardHeader>
          <div className="bg-info/12 border-info/25 text-info-label mb-2 flex h-11 w-11 items-center justify-center rounded-xl border">
            <KeyRound className="h-5 w-5" />
          </div>
          <CardTitle className="text-xl">Silo Bins is not configured yet</CardTitle>
          <CardDescription>
            {isAdmin
              ? `Set the Silo Server Base URL and scoped API key in Admin → Plugins → Silo Bins to enable delegated ${terms.group_plural}, ${terms.subgroup_plural}, ${terms.collection_plural.toLowerCase()}, and home layouts.`
              : "A server administrator needs to finish configuring the Silo Bins plugin before it can be used."}
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-wrap gap-2">
          {isAdmin ? (
            <Button asChild>
              <a href="/admin/plugins">
                <ExternalLink className="h-4 w-4" />
                Open Silo Plugins
              </a>
            </Button>
          ) : (
            <Button asChild variant="outline">
              <a href="/">Return to Silo</a>
            </Button>
          )}
        </CardContent>
      </Card>
    </div>
  );
}

export function NoAccessScreen({ username }: { username: string }) {
  const { terms } = useTerms();
  return (
    <div className="py-12">
      <Card className="mx-auto max-w-xl">
        <CardHeader>
          <div className="bg-secondary border-border text-muted-foreground mb-2 flex h-11 w-11 items-center justify-center rounded-xl border">
            <Boxes className="h-5 w-5" />
          </div>
          <CardTitle className="text-xl">No {terms.group_singular} Assigned</CardTitle>
          <CardDescription>
            Your account (<strong>{username || "current user"}</strong>) is not currently a member
            or {terms.manager_role.toLowerCase()} of any {terms.group_singular}. Ask your server
            administrator to assign your Access Group to a {terms.group_singular}.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <Button asChild variant="outline">
            <a href="/">Return to Silo</a>
          </Button>
        </CardContent>
      </Card>
    </div>
  );
}

export function LoadingView({ label = "Loading..." }: { label?: string }) {
  return (
    <div className="flex min-h-[260px] flex-col items-center justify-center gap-3 py-12">
      <Loader2 className="text-muted-foreground h-6 w-6 animate-spin" />
      <p className="text-muted-foreground text-sm">{label}</p>
    </div>
  );
}

export function ErrorBanner({ message, onRetry }: { message: string; onRetry?: () => void }) {
  return (
    <div
      role="alert"
      className="border-destructive/35 bg-destructive/10 text-destructive-label flex flex-wrap items-center justify-between gap-3 rounded-xl border px-4 py-3 text-sm"
    >
      <div className="flex items-center gap-2.5">
        <AlertTriangle className="h-4 w-4 shrink-0" />
        <span>{message}</span>
      </div>
      {onRetry && (
        <Button size="sm" variant="outline" onClick={onRetry}>
          <RefreshCw className="h-3.5 w-3.5" />
          Retry
        </Button>
      )}
    </div>
  );
}

export function EmptyPanel({
  icon: Icon,
  title,
  description,
  action,
  className,
}: {
  icon: LucideIcon;
  title: string;
  description: string;
  action?: ReactNode;
  className?: string;
}) {
  return (
    <div
      className={cn(
        "surface-panel-subtle flex flex-col items-center justify-center gap-3 px-6 py-12 text-center",
        className,
      )}
    >
      <div className="bg-secondary/80 border-border/70 flex h-11 w-11 items-center justify-center rounded-xl border">
        <Icon className="text-muted-foreground h-5 w-5" aria-hidden="true" />
      </div>
      <div className="max-w-md space-y-1">
        <p className="text-sm font-semibold">{title}</p>
        <p className="text-muted-foreground text-xs leading-relaxed">{description}</p>
      </div>
      {action ? <div className="pt-1">{action}</div> : null}
    </div>
  );
}

export function KpiCard({
  label,
  value,
  subtext,
  icon: Icon,
  progress,
  indicatorClassName,
  badge,
}: {
  label: string;
  value: ReactNode;
  subtext?: ReactNode;
  icon?: LucideIcon;
  progress?: number;
  indicatorClassName?: string;
  badge?: ReactNode;
}) {
  return (
    <Card className="gap-3 py-5">
      <CardContent className="space-y-3">
        <div className="flex items-start justify-between gap-2">
          <span className="text-muted-foreground text-xs font-medium tracking-wide uppercase">
            {label}
          </span>
          {badge ??
            (Icon ? (
              <span className="bg-secondary/80 text-muted-foreground flex h-8 w-8 items-center justify-center rounded-lg">
                <Icon className="h-4 w-4" />
              </span>
            ) : null)}
        </div>
        <div className="text-2xl font-bold tracking-tight tabular-nums">{value}</div>
        {typeof progress === "number" ? (
          <Progress value={progress} indicatorClassName={indicatorClassName} />
        ) : null}
        {subtext ? <div className="text-muted-foreground text-xs leading-snug">{subtext}</div> : null}
      </CardContent>
    </Card>
  );
}

export function ConfirmActionDialog({
  open,
  onOpenChange,
  title,
  description,
  confirmLabel = "Confirm",
  destructive = true,
  busy = false,
  onConfirm,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description: ReactNode;
  confirmLabel?: string;
  destructive?: boolean;
  busy?: boolean;
  onConfirm: () => void | Promise<void>;
}) {
  return (
    <AlertDialog open={open} onOpenChange={onOpenChange}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          <AlertDialogDescription>{description}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel disabled={busy}>Cancel</AlertDialogCancel>
          <AlertDialogAction
            disabled={busy}
            className={
              destructive
                ? "bg-destructive-fill text-destructive-foreground hover:bg-destructive-fill/90"
                : undefined
            }
            onClick={(e) => {
              e.preventDefault();
              void onConfirm();
            }}
          >
            {busy ? "Working..." : confirmLabel}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
