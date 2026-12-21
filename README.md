# Silo Bins

[**Explore the showcase →**](https://bakes82.github.io/silo-bins/) · [Browse all UI screenshots](https://bakes82.github.io/silo-bins/screenshots.html) · [Watch the full tour (3:32)](https://bakes82.github.io/silo-bins/#film)

Delegated group administration plugin for **[Silo Server](https://github.com/bakes82/silo-server)** — manage isolated groups (**Bins**) with hard stream/transcode ceilings, nested tiers (**Bays** / **Sub-Bins**), viewing schedules (**Gate Hours**), temporary unlocks (**Gate Passes**), shared collections (**Crates**), scoped Home screens, operational activity (**Bin Ledger**), analytics (**Almanac**), live broadcasts (**Town Crier**), and a customizable server-wide vocabulary.

---

## Key Capabilities

### Server Owner Setup (`/owner`)
- **Delegated Bins & Hard Ceilings:** Bind top-level Silo Access Groups 1:1 to self-contained Bins with hard concurrent stream/transcode pools, VIP preemption priority, **Oversubscribed** vs **Strict Seats** budgets, reusable **Templates**, and per-Bin capability toggles.
- **Co-Manager Scoped Roles:** Assign **Full Managers** (`Bin Steward`) and day-to-day **Helpers** (`Bin Helper`, who can approve requests, pause/stop streams, grant time rewards, and issue bounded passes without modifying accounts, structure, or webhooks).
- **Owner-Only Cross-Bin Demand Radar:** Surface overlapping media requests across multiple Bins with 1-click bulk approval while keeping Bins 100% blind to each other.
- **Service Health & Scheduled Maintenance Notices:** Real-time watchdog freshness, expiry reconciliation backlog, storage durability, upstream Silo status, truthful playback-admission mode, and informational maintenance banners.
- **Server-Wide Variable Terminology:** Choose between **Silo Farm** *(default: Bin, Bay, Bin Steward, Gate Hours, Gate Pass, Crates, Fresh Harvest, Almanac, Bin Ledger, Town Crier, Time Reserve, Dispatch Queue)*, **Generic** *(Bin, Sub-Bin, Bin Manager, Schedules & Limits, Temporary Pass, Shared Collections, New This Week, Insights, Bin Activity, Broadcast, Time Bank, Approval Inbox)*, or **Custom** (override any of the 23 variables with a live UI preview).

### Everyday Manager & Helper Workspace (`/`)
Streamlined 4-item navigation (**Home**, **Requests**, **Members**, **Settings**) with full deep-link compatibility:
- **Home:** People-first dashboard with live watching cards, versioned effective-policy explanations (`Gate Closed until 7:00 AM`, remaining allowance, caveats), 2-tap profile-scoped `+15 min` / `+30 min` / `Pause` actions, **Group Gate Pass**, **Town Crier** live stream broadcasts, **Bin Ledger** (with safe compensating undo), and collapsible **Flow Ceiling & Diagnostics**.
- **Requests:** Unified **Dispatch Queue / Approval Inbox** merging extra-time asks, title-pass asks, reward requests, and media requests with durable decision receipts, concurrent-decision conflict handling (`409 already_decided`), in-app notifications, and **Auto-Rules** moderation.
- **Members:**
  - **People & Setup:** Guided 4-step **Bin Setup & Handoff** checklist, seat-aware add flows (Invite Bin Helper, Add Shared Profile, Add Separate Account, Add Temporary Guest), nested **Bays / Sub-Bins**, friendly device nicknames + new-device login alerts.
  - **Gate Hours / Schedules:** Plain-English **Quick Schedules** with live policy preview, date-bounded **Open-Gate Exceptions**, 4-step **Advanced Time Rules** (device-type filters, daily/weekend/weekly budgets, calm countdown warnings, finish-current-title grace), weekly calendar view, and **Time Reserve / Rewards** (configurable presets + past-entry autocomplete + rollover).
  - **Gate Passes / Temporary Access:** Intent-driven title unlocks, download/stream boosts, and guest expirations with truthful rollback-pending/superseded conflict tracking and safe rollback retry.
  - **Invites & Setup:** Email invites (including safely verified Helper handoff), bounded signup codes with QR guest passes, and per-Bay onboarding guidelines.
- **Settings:** Ownership-tagged **Crates / Shared Collections** with guided **Share a Crate** permission-filtered Home preview, scoped & scheduled **Home Screen** designer, **Almanac / Insights**, and Silo-native **Discord & Generic HMAC-SHA256 Webhooks**.

### Member Hub (`My Bin`)
- Lazy-loaded landing centered on effective viewing status, contextual quick actions (`Ask for Gate Pass`, `Request Reward`, `Something isn't working?` redacted diagnostics), **Fresh Harvest / New This Week** profile-filtered arrivals, **My Requests** progress timelines + follow subscriptions, **My Devices** self-service active playback & login-session controls, and **Almanac & Crates**.

---

## Silo permissions

Install Bins and approve its requested permissions in **Admin → Plugins**. Silo
supplies API access automatically; no server URL or personal API key is required.
Bins requires `admin:users` and `admin:access-groups:read`. Profile management,
collections, Home sections, catalog reads, subgroup management, invitations,
request moderation, session telemetry, and session controls are optional grants.
Features without their grants stay unavailable. The owner permission checklist groups
related grants, links feature prerequisites, and separates explicitly approved scopes
from effective access supplied by another scope.

Gate Hours watchdog enforcement needs `admin:sessions:control` and either
`admin:sessions:summary:read` or `admin:monitor:read`. Stored rules remain visible
when enforcement is suspended; the watchdog reports the missing prerequisites.
History-based budgets still follow their configured degraded-history policy when
monitoring is unavailable. Fresh Harvest only needs catalog access; title unlocks
also need profile editing.

Before withdrawing `admin:users:profiles`, end active title-unlock passes and
verify cleanup in **Owner → Service Health & Notices**. Revocation blocks new
upstream operations but does not remove title allowances already applied in Silo.
The owner recovery panel lists active unlocks and pending cleanup, including passes
from removed Bins. Restore profile permission, then retry cleanup. The retry uses
current permissions and preserves pending records until removal succeeds; expiry
is not enforced independently by Silo today.

Bins resolves host grants on each capability decision. Open pages refresh on focus,
permission-denied responses, and once per minute while visible. Optional grants
remain independently selectable; withdrawing one does not withdraw its related grants.

An update requiring additional permissions waits for administrator approval.
New optional permissions remain unapproved until the administrator grants them.
Bins reads current credentials from the host before each API operation, keeps
them in memory, and preserves delegated-user audit headers. Revoked access never
falls back to a previously configured key.

Older hosts that do not implement plugin grants can still use an explicitly
configured legacy server URL and scoped API key. This fallback is only available
when the host reports that automatic credentials are unsupported. Grant only the
required permissions and optional capabilities you intend to use; an elevated
rate tier can help with mirror synchronization and Home updates.

Development currently pins the matching SDK fork commit for integration. Replace
that fork dependency with the released upstream SDK tag before upstream release.

---

## Development, Testing & Packaging

### Frontend (`web/`)
```bash
cd web
npm ci
npm run typecheck      # tsc --noEmit
npm run build          # builds embedded UI into ../internal/ui/dist
npm run test:ui        # Playwright browser regression tests
```

### Backend (Go 1.26+)
```bash
go vet ./...
go test -race -count=1 ./...
```

### Deterministic Release Packaging
```bash
chmod +x scripts/package.sh
./scripts/package.sh
# Override release version consistently across archive, packaged manifest & binary:
VERSION=0.2.0 ./scripts/package.sh
# Run isolated packaging & provenance verification suite:
./scripts/test_package.sh
```
`scripts/package.sh` deterministically typechecks and builds the frontend, verifies the frontend source digest (`internal/ui/dist/.source-digest`), compiles the static Go plugin binary with `-X main.buildVersion`, stamps the binary SHA-256 into `manifest.json`, and outputs `dist/silo-bins-<version>-<os>-<arch>.zip`.

---

## Repository Layout

```text
.
├── main.go                     # Plugin entrypoint, manifest version/checksum loader & lifecycle
├── manifest.json               # Silo plugin manifest & config schema
├── internal/
│   ├── store/                  # Atomic, dir-fsynced JSON store with BatchUpdate & secondary indexes
│   ├── siloclient/             # Strict paginated Silo Admin HTTP client
│   ├── service/                # Authorization, policies, routines, passes, mirrors, terminology & jobs
│   ├── server/                 # Authenticated HTTP API routes & SPA serving
│   └── ui/                     # Embedded production web bundle (internal/ui/dist)
├── web/                        # React 19 + TypeScript + Tailwind v4 SPA & Playwright UI tests
└── scripts/                    # Deterministic packager, packaging tests & local demo seeder
```
