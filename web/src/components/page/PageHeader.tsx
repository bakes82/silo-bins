import type { ReactNode } from "react";

import { cn } from "@/lib/utils";

export interface PageHeaderProps {
  title: ReactNode;
  subtitle?: ReactNode;
  actions?: ReactNode;
  eyebrow?: ReactNode;
  className?: string;
}

export function PageHeader({ title, subtitle, actions, eyebrow, className }: PageHeaderProps) {
  return (
    <header
      className={cn(
        "page-header mb-8 flex min-w-0 flex-wrap items-start justify-between gap-x-6 gap-y-3",
        className,
      )}
    >
      <div className="min-w-0 space-y-2">
        {eyebrow}
        <h1 className="text-[1.75rem] leading-[1.15] font-bold tracking-[-0.035em] text-balance break-words sm:text-[2rem]">
          {title}
        </h1>
        {subtitle ? (
          <p className="text-muted-foreground max-w-[72ch] text-sm leading-relaxed">{subtitle}</p>
        ) : null}
      </div>
      {actions ? (
        <div className="ms-auto flex flex-wrap items-center gap-2">{actions}</div>
      ) : null}
    </header>
  );
}

export function PageFrame({ className, children }: { className?: string; children: ReactNode }) {
  return <div className={cn("mx-auto w-full max-w-[1560px] min-w-0", className)}>{children}</div>;
}

export function PageColumn({
  width = "full",
  className,
  children,
}: {
  width?: "settings" | "full";
  className?: string;
  children: ReactNode;
}) {
  return (
    <div
      className={cn(
        "@container w-full min-w-0",
        width === "settings" ? "max-w-[70rem]" : "max-w-none",
        className,
      )}
    >
      {children}
    </div>
  );
}
