import type { LucideIcon } from "lucide-react";
import type { MouseEvent, ReactNode } from "react";

import { cn } from "@/lib/utils";

interface SideNavSectionProps {
  label: string;
  id: string;
  idPrefix: string;
  children: ReactNode;
}

export function SideNavSection({ label, id, idPrefix, children }: SideNavSectionProps) {
  const headingId = `${idPrefix}-${id}`;
  return (
    <div role="group" aria-labelledby={headingId}>
      <h3
        id={headingId}
        className="text-muted-foreground mb-2 px-2 text-[0.625rem] font-semibold tracking-[0.18em] uppercase"
      >
        {label}
      </h3>
      <ul className="list-none space-y-0.5">{children}</ul>
    </div>
  );
}

interface SideNavItemProps {
  label: string;
  icon: LucideIcon;
  active?: boolean;
  badge?: ReactNode;
  href?: string;
  onClick?: (event: MouseEvent<HTMLElement>) => void;
}

export function SideNavItem({
  label,
  icon: Icon,
  active = false,
  badge,
  href,
  onClick,
}: SideNavItemProps) {
  const className = cn(
    "relative flex w-full items-center gap-2.5 rounded-xl px-3 py-2.5 text-start text-[0.8125rem] font-medium transition-colors duration-150",
    active
      ? "text-primary bg-accent"
      : "text-muted-foreground hover:text-foreground hover:bg-accent/70",
  );

  const inner = (
    <>
      {active && (
        <span
          className="absolute start-[-12px] top-1/2 h-[18px] w-[3px] -translate-y-1/2 rounded-e-sm"
          style={{ background: "var(--primary)" }}
        />
      )}
      <span className="flex w-[18px] flex-shrink-0 items-center justify-center">
        <Icon className="h-[18px] w-[18px]" />
      </span>
      <span className="flex min-w-0 flex-1 flex-wrap items-center justify-between gap-x-2.5 gap-y-1">
        <span className="line-clamp-2 min-w-0 break-words">{label}</span>
        {badge && <span className="flex max-w-full leading-tight wrap-anywhere">{badge}</span>}
      </span>
    </>
  );

  const ariaCurrent = active ? "page" : undefined;

  return (
    <li>
      {href ? (
        <a href={href} onClick={onClick} aria-current={ariaCurrent} className={className}>
          {inner}
        </a>
      ) : (
        <button type="button" onClick={onClick} aria-current={ariaCurrent} className={className}>
          {inner}
        </button>
      )}
    </li>
  );
}
