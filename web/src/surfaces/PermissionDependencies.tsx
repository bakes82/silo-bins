import { Badge } from "@/components/ui/badge";
import { useTerms } from "@/lib/terminology";
import type { ScopeStatusItem, ServerCapabilities } from "@/types";

const scopeId = (scope: string) => `permission-${scope.replaceAll(":", "-")}`;

function PermissionLink({ scope }: { scope: string }) {
  return (
    <a
      className="underline underline-offset-2 [overflow-wrap:anywhere]"
      href={`#${scopeId(scope)}`}
      onClick={(event) => {
        event.preventDefault();
        const row = document.getElementById(scopeId(scope));
        row?.scrollIntoView({ block: "center", behavior: "smooth" });
        row?.focus({ preventScroll: true });
      }}
    >
      {scope}
    </a>
  );
}

export function PermissionDependencies({
  capabilities,
}: {
  capabilities: ServerCapabilities;
}) {
  const { terms } = useTerms();
  const items = capabilities.scope_items ?? [];
  const c = capabilities;
  const groups = [
    {
      title: "Core membership",
      scopes: [
        "admin:users",
        "admin:access-groups:read",
        "admin:access-groups:subgroups",
      ],
    },
    {
      title: "Profiles & catalog",
      scopes: ["admin:users:profiles", "admin:users:catalog:read"],
    },
    {
      title: `${terms.collection_plural} & Home`,
      scopes: ["admin:users:collections", "admin:users:sections"],
    },
    {
      title: `Playback & ${terms.schedules}`,
      scopes: [
        "admin:monitor:read",
        "admin:sessions:summary:read",
        "admin:sessions:control",
      ],
    },
    {
      title: "Invitations & requests",
      scopes: ["admin:invitations", "admin:requests:moderate"],
    },
  ];
  const known = new Set(groups.flatMap((group) => group.scopes));
  if (items.some((item) => !known.has(item.scope)))
    groups.push({
      title: "Other permissions",
      scopes: items
        .filter((item) => !known.has(item.scope))
        .map((item) => item.scope),
    });
  const feature = (
    label: string,
    available: boolean,
    requirements: string[][],
    note?: string,
  ) => (
    <li className="space-y-1">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium">{label}</span>
        <Badge variant={available ? "success" : "warning"}>
          {available ? "Available" : "Unavailable"}
        </Badge>
      </div>
      <p className="text-muted-foreground">
        Requires{" "}
        {requirements.map((alternatives, i) => (
          <span key={alternatives.join()}>
            {i > 0 && " + "}
            {alternatives.map((scope, j) => (
              <span key={scope}>
                {j > 0 && " or "}
                <PermissionLink scope={scope} />
              </span>
            ))}
          </span>
        ))}
        .
      </p>
      {note && <p className="text-muted-foreground">{note}</p>}
    </li>
  );
  function dependencies(item: ScopeStatusItem) {
    switch (item.scope) {
      case "admin:users:profiles":
        return (
          <>
            {feature(
              "Title unlocks",
              c.profiles && c.catalog_read,
              [[item.scope], ["admin:users:catalog:read"]],
              "Restore profile permission to remove an expired title allowance. Existing passes still need cleanup after revocation.",
            )}
          </>
        );
      case "admin:users:catalog:read":
        return (
          <>
            {feature(
              terms.new_arrivals,
              c.catalog_read,
              [[item.scope]],
              "Reading new arrivals does not require profile editing.",
            )}
          </>
        );
      case "admin:users:collections":
        return (
          <>
            {feature(
              `Pin ${terms.collection_plural.toLowerCase()} to Home`,
              c.collections && c.home_sections,
              [[item.scope], ["admin:users:sections"]],
              "Collections work independently of Home pinning. Existing collections remain after revocation.",
            )}
          </>
        );
      case "admin:users:sections":
        return (
          <li className="text-muted-foreground">
            System Home rows need this permission. Collection rows also need{" "}
            <PermissionLink scope="admin:users:collections" />. Applied Home
            layouts remain after revocation.
          </li>
        );
      case "admin:sessions:control":
        return (
          <>
            {feature(
              `${terms.schedules} watchdog enforcement`,
              c.sessions_control && (c.sessions_summary || c.monitor_read),
              [
                [item.scope],
                ["admin:sessions:summary:read", "admin:monitor:read"],
              ],
              "Stored rules remain configured while enforcement is suspended.",
            )}
            {feature(
              `${terms.group_watch_pass} with title unlock`,
              c.sessions_control && c.profiles && c.catalog_read,
              [
                [item.scope],
                ["admin:users:profiles"],
                ["admin:users:catalog:read"],
              ],
            )}
          </>
        );
      case "admin:sessions:summary:read":
        return (
          <li className="text-muted-foreground">
            Also supplied by <PermissionLink scope="admin:monitor:read" />.
            Revoking this grant alone does not remove visibility while
            monitoring remains approved.
          </li>
        );
      case "admin:monitor:read":
        return (
          <li className="text-muted-foreground">
            Daily and weekly budgets need history. Without it, they follow each
            rule’s degraded-history policy; remaining time is not fully
            measured. Summary-only access retains live visibility.
          </li>
        );
      case "admin:access-groups:subgroups":
        return (
          <li className="text-muted-foreground">
            Existing groups stay readable through required{" "}
            <PermissionLink scope="admin:access-groups:read" />.
          </li>
        );
      case "admin:users":
        return (
          <li className="text-muted-foreground">
            Includes profile listing and login-session sign-out. Profile editing
            and playback control have separate grants below.
          </li>
        );
      default:
        return null;
    }
  }
  return (
    <div className="space-y-5">
      <p className="text-muted-foreground text-xs">
        Optional grants are independent. Linked prerequisites determine feature
        availability; removing one grant does not remove the others. Bin
        settings and delegated roles can further restrict access.
      </p>
      {groups.map((group) => {
        const rows = group.scopes.flatMap(
          (scope) => items.find((item) => item.scope === scope) ?? [],
        );
        if (!rows.length) return null;
        return (
          <section
            key={group.title}
            aria-label={group.title}
            className="space-y-2"
          >
            <h3 className="text-sm font-semibold">{group.title}</h3>
            <ul className="divide-border divide-y rounded-xl border">
              {rows.map((item) => (
                <li
                  id={scopeId(item.scope)}
                  tabIndex={-1}
                  key={item.scope}
                  className="scroll-mt-4 space-y-2 p-3.5 focus:outline-2 focus:outline-primary"
                >
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <code className="min-w-0 text-xs font-semibold [overflow-wrap:anywhere]">
                      {item.scope}
                    </code>
                    <div className="flex flex-wrap gap-1.5">
                      <Badge variant="outline">
                        {item.required ? "Required" : "Optional"}
                      </Badge>
                      <Badge
                        variant={
                          item.explicit_granted === true
                            ? "success"
                            : "secondary"
                        }
                      >
                        {item.explicit_granted === true
                          ? "Approved"
                          : item.explicit_granted === false
                            ? "Not explicitly approved"
                            : "Approval unknown"}
                      </Badge>
                      <Badge variant={item.granted ? "success" : "warning"}>
                        {item.granted ? "Effective access" : "No access"}
                      </Badge>
                    </div>
                  </div>
                  <p className="text-muted-foreground text-xs">
                    {item.summary}
                  </p>
                  {!!item.effective_via?.length && (
                    <p className="text-xs">
                      Access supplied by{" "}
                      {item.effective_via.map((scope, i) => (
                        <span key={scope}>
                          {i > 0 && ", "}
                          <>
                            {items.some((item) => item.scope === scope) ? (
                              <PermissionLink scope={scope} />
                            ) : (
                              <code>{scope}</code>
                            )}
                          </>
                        </span>
                      ))}
                    </p>
                  )}
                  <ul className="border-border ml-1 space-y-3 border-l-2 pl-3 text-xs leading-relaxed">
                    {dependencies(item)}
                  </ul>
                  {item.note && (
                    <p className="text-muted-foreground text-xs">{item.note}</p>
                  )}
                </li>
              ))}
            </ul>
          </section>
        );
      })}
    </div>
  );
}
