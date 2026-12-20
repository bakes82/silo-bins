#!/usr/bin/env python3
"""
Idempotent 90-day multi-Bin datacenter demo data generator for Silo Server + Silo Bins.

Populates:
  1. Additional playable hard-linked movies & weekly TV episodes staggered across 90 days
     (triggers Silo's real library scan so TMDB/TVDB metadata & posters load cleanly).
  2. Multiple hosted datacenter Bins on Owner Setup (Extended Family Bin, Smith Household Bin,
     College Crew Bin) with Bin Templates, Sub-Bins, members, and varied Upgrade Radar states.
  3. 90 days of 100% REMOTE datacenter playback history (`admin_playback_history`), including:
       - Authentic back-to-back episode binge streaks (4-5 episodes in a row!)
       - Calibrated today's watch time (Family Kids 3h 04m / 3h with final play crossing cap!)
       - Correlated Time Controls stopped/killed plays (quota_stop, schedule_stop, freeze_stop,
         manual stop, plus core VIP preemption)
       - Repeat transcoders (PGS subtitle burn-in, unsupported codec, bandwidth cap)
       - Simultaneous multi-IP & IP/device sprawl alerts
       - Early drop-offs (<20%), buffering friction, and heavy pauses
  4. Realistic pending/approved/downloading/completed/declined media requests — including
     pre-1990 (The Terminator, 1984) and Keanu Reeves (John Wick, 2014) to test rich auto-rules!
  5. Silo Bins demo state: Sub-Bin invite codes, active Timed Passes, Seasonal Home Screen,
     and rich metadata Request Auto-Moderation Rules (ready for Dry-Run Preview!).

Safe to re-run anytime: only replaces records tagged with `seed-90d-*` / `seed-req-*` / `seed_kill_*`.
"""

from __future__ import annotations

import argparse
import datetime as dt
import http.cookiejar
import json
import random
import subprocess
import sys
import time
import urllib.error
import urllib.request
from typing import Any


NEW_MOVIES = [
    ("movies", "The Martian (2015)", "The Martian (2015).mp4"),
    ("movies", "Ex Machina (2014)", "Ex Machina (2014).mp4"),
    ("movies", "Dune Part Two (2024)", "Dune Part Two (2024).mp4"),
    ("movies", "Oppenheimer (2023)", "Oppenheimer (2023).mp4"),
    ("movies", "Mad Max Fury Road (2015)", "Mad Max Fury Road (2015).mp4"),
    ("kids", "Inside Out (2015)", "Inside Out (2015).mp4"),
    ("kids", "Moana (2016)", "Moana (2016).mp4"),
    ("kids", "Ratatouille (2007)", "Ratatouille (2007).mp4"),
    ("kids", "How to Train Your Dragon (2010)", "How to Train Your Dragon (2010).mp4"),
]

NEW_EPISODES = [
    ("Bluey (2018)", "Season 01", [f"Bluey (2018) - S01E{ep:02d}.mp4" for ep in range(4, 11)]),
    ("Stranger Things (2016)", "Season 01", [f"Stranger Things (2016) - S01E{ep:02d}.mp4" for ep in range(4, 9)]),
    ("The Office (2005)", "Season 01", [f"The Office (2005) - S01E{ep:02d}.mp4" for ep in range(4, 7)]),
    ("The Office (2005)", "Season 02", [f"The Office (2005) - S02E{ep:02d}.mp4" for ep in range(1, 5)]),
]


def run_cmd(cmd: list[str], stdin_text: str | None = None, check: bool = True) -> str:
    res = subprocess.run(cmd, input=stdin_text, text=True, capture_output=True, check=False)
    if check and res.returncode != 0:
        raise RuntimeError(f"Command failed ({res.returncode}): {' '.join(cmd)}\n{res.stderr}")
    return res.stdout


def psql(pg_container: str, sql: str) -> str:
    return run_cmd(
        [
            "podman", "exec", "-i", pg_container,
            "psql", "-U", "silo", "-d", "silo",
            "-v", "ON_ERROR_STOP=1", "-At", "-F", "\t",
        ],
        stdin_text=sql,
    )


def sql_str(val: str | None) -> str:
    if val is None:
        return "NULL"
    return "'" + val.replace("'", "''") + "'"


def sql_text_array(items: list[str] | None) -> str:
    if not items:
        return "NULL"
    escaped = ",".join('"' + x.replace("\\", "\\\\").replace('"', '\\"') + '"' for x in items)
    return sql_str("{" + escaped + "}") + "::text[]"


class SiloClient:
    def __init__(self, base_url: str, install_id: int) -> None:
        self.base_url = base_url.rstrip("/")
        self.install_id = install_id
        self.cj = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.cj))
        self.headers: dict[str, str] = {"Accept": "application/json"}

    def req_with_etag(self, method: str, path: str, body: Any = None, if_match: str = "") -> tuple[int, Any, str]:
        data = json.dumps(body).encode() if body is not None else None
        h = dict(self.headers)
        if body is not None:
            h["Content-Type"] = "application/json"
        if if_match:
            h["If-Match"] = if_match
        r = urllib.request.Request(self.base_url + path, data=data, headers=h, method=method)
        try:
            with self.opener.open(r, timeout=20) as resp:
                raw = resp.read().decode()
                return resp.status, (json.loads(raw) if raw.strip() else None), resp.headers.get("ETag", "")
        except urllib.error.HTTPError as exc:
            raw = exc.read().decode()
            try:
                parsed = json.loads(raw) if raw.strip() else raw
            except Exception:
                parsed = raw
            return exc.code, parsed, ""

    def req(self, method: str, path: str, body: Any = None) -> tuple[int, Any]:
        st, parsed, _ = self.req_with_etag(method, path, body)
        return st, parsed

    def login(self, username: str, password: str) -> None:
        st, login = self.req("POST", "/api/v2/auth/login", {"username": username, "password": password})
        if st >= 400:
            raise RuntimeError(f"Login failed ({st}): {login}")
        token = login.get("access_token") or login.get("token")
        self.headers["Authorization"] = f"Bearer {token}"
        _, profs = self.req("GET", "/api/v2/profiles")
        primary = next((p["id"] for p in profs.get("items", []) if p.get("is_primary")), profs["items"][0]["id"])
        self.headers["X-Profile-ID"] = primary
        self.req("POST", "/api/v2/auth/plugin-launch", {"installation_id": self.install_id})

    def plugin_path(self, suffix: str) -> str:
        return f"/api/v2/plugin-content/plugins/{self.install_id}{suffix}"


def phase1_seed_media_and_stagger_dates(
    app_container: str,
    pg_container: str,
    client: SiloClient,
    days: int,
    skip_scan: bool,
) -> None:
    print(f"[1/5] Seeding additional movies & weekly TV episodes across {days} days...")
    src_mp4 = "/var/lib/silo/media/movies/The Matrix (1999)/The Matrix (1999).mp4"

    shell_lines = ["set -e", f'SRC="{src_mp4}"', '[ -f "$SRC" ]']
    for folder, dirname, fname in NEW_MOVIES:
        target_dir = f"/var/lib/silo/media/{folder}/{dirname}"
        target_file = f"{target_dir}/{fname}"
        shell_lines.append(f'mkdir -p "{target_dir}" && [ -f "{target_file}" ] || ln "$SRC" "{target_file}"')

    for show, season, files in NEW_EPISODES:
        target_dir = f"/var/lib/silo/media/tv/{show}/{season}"
        shell_lines.append(f'mkdir -p "{target_dir}"')
        for fname in files:
            target_file = f"{target_dir}/{fname}"
            shell_lines.append(f'[ -f "{target_file}" ] || ln "$SRC" "{target_file}"')

    run_cmd(["podman", "exec", app_container, "sh", "-c", "\n".join(shell_lines)])

    if not skip_scan:
        print("      Triggering Silo library scans (Movies, Kids Movies, TV Shows)...")
        for lib_id in ("1", "2", "3"):
            st, _ = client.req("POST", "/api/v2/scan", {"library_id": lib_id})
            print(f"      - library {lib_id}: HTTP {st}")
        print("      Waiting 10s for Silo scanner & metadata matcher...")
        time.sleep(10)

    rows = psql(
        pg_container,
        """
        SELECT mf.id, mf.content_id, COALESCE(mf.episode_id, ''), mf.file_path,
               COALESCE(e.season_number, 0), COALESCE(e.episode_number, 0)
        FROM media_files mf
        LEFT JOIN episodes e ON e.content_id = mf.episode_id
        ORDER BY mf.media_folder_id, mf.content_id, COALESCE(e.season_number, 0), COALESCE(e.episode_number, 0), mf.id;
        """,
    ).strip().splitlines()

    now = dt.datetime.now(dt.timezone.utc)
    movie_files = []
    series_episodes: dict[str, list[tuple[int, str, str, int, int]]] = {}
    for line in rows:
        if not line:
            continue
        mf_id_s, cid, ep_id, fpath, snum_s, enum_s = line.split("\t")
        mf_id, snum, enum = int(mf_id_s), int(snum_s), int(enum_s)
        if ep_id:
            series_episodes.setdefault(cid, []).append((mf_id, cid, ep_id, snum, enum))
        else:
            movie_files.append((mf_id, cid, fpath))

    sql_updates = ["BEGIN;"]
    n_movies = max(1, len(movie_files))
    for idx, (mf_id, cid, fpath) in enumerate(movie_files):
        recent_boost = any(k in fpath for k in ("Dune Part Two", "Oppenheimer", "Inside Out", "Moana", "The Martian"))
        if recent_boost:
            days_ago = max(1, int(14 - (idx % 6) * 2))
        else:
            days_ago = max(15, int((days - 3) - (idx * max(1, (days - 20)) / n_movies)))
        ts = (now - dt.timedelta(days=days_ago, hours=(idx * 3) % 18)).isoformat()
        sql_updates.append(
            f"UPDATE media_files SET created_at = {sql_str(ts)}, updated_at = {sql_str(ts)}, file_modified_at = {sql_str(ts)} WHERE id = {mf_id};"
        )
        sql_updates.append(
            f"UPDATE media_items SET created_at = {sql_str(ts)}, updated_at = {sql_str(ts)} WHERE content_id = {sql_str(cid)};"
        )

    for cid, eps in series_episodes.items():
        eps.sort(key=lambda x: (x[3], x[4]))
        count = len(eps)
        first_ts = None
        last_ts = None
        for idx, (mf_id, _cid, ep_id, snum, enum) in enumerate(eps):
            span = max(1, count - 1)
            days_ago = int(round(78 - (idx / span) * 76)) if count > 1 else 20
            ts = (now - dt.timedelta(days=max(1, days_ago), hours=(enum * 2) % 14)).isoformat()
            if first_ts is None:
                first_ts = ts
            last_ts = ts
            sql_updates.append(
                f"UPDATE media_files SET created_at = {sql_str(ts)}, updated_at = {sql_str(ts)}, file_modified_at = {sql_str(ts)} WHERE id = {mf_id};"
            )
            sql_updates.append(
                f"UPDATE episodes SET created_at = {sql_str(ts)}, updated_at = {sql_str(ts)} WHERE content_id = {sql_str(ep_id)};"
            )
        if first_ts and last_ts:
            sql_updates.append(
                f"UPDATE media_items SET created_at = {sql_str(first_ts)}, updated_at = {sql_str(last_ts)} WHERE content_id = {sql_str(cid)};"
            )

    sql_updates.append("COMMIT;")
    psql(pg_container, "\n".join(sql_updates))
    print(f"      Staggered {len(movie_files)} movies and {sum(len(v) for v in series_episodes.values())} episodes across {days} days.")


def phase2_ensure_multi_bins(client: SiloClient) -> dict[str, str]:
    """Ensure 3 realistic hosted datacenter Bins + Templates + Accounts exist."""
    print("[2/5] Ensuring multi-Bin datacenter topology (3 Bins + Templates + Members)...")
    _, owner = client.req("GET", client.plugin_path("/api/owner/overview"))
    existing_bins = {p["name"]: p for p in (owner.get("bins") or [])}
    existing_tpls = {t["name"]: t for t in (owner.get("bin_templates") or [])}
    top_groups = {g["name"]: g for g in (owner.get("top_level_groups") or [])}
    users_by_name = {u["username"]: u for u in (owner.get("candidate_users") or [])}

    # Ensure Plan A & Plan B templates
    tpl_ids: dict[str, str] = {}
    for tpl in [
        {
            "name": "Plan A — Family Plus (10S / 3T)",
            "description": "Large extended-family datacenter plan with Sub-Bins, Insights, and Home layout control.",
            "max_accounts": 8,
            "budget_mode": "oversubscribed",
            "allow_sub_bins": True,
            "allow_shared_collections": True,
            "allow_home_layout": True,
            "allow_stop_streams": True,
            "allow_request_moderation": True,
            "allow_insights": True,
            "auto_apply_home_layout": True,
            "dormant_auto_disable_days": 90,
            "recommended_group_max_streams": 10,
            "recommended_group_max_transcodes": 3,
        },
        {
            "name": "Plan B — Standard Household (5S / 2T)",
            "description": "Standard hosted household/friends plan with 5 shared streams and 2 transcodes.",
            "max_accounts": 6,
            "budget_mode": "oversubscribed",
            "allow_sub_bins": True,
            "allow_shared_collections": True,
            "allow_home_layout": True,
            "allow_stop_streams": True,
            "allow_request_moderation": True,
            "allow_insights": True,
            "auto_apply_home_layout": True,
            "dormant_auto_disable_days": 60,
            "recommended_group_max_streams": 5,
            "recommended_group_max_transcodes": 2,
        },
    ]:
        if tpl["name"] in existing_tpls:
            tpl_ids[tpl["name"]] = existing_tpls[tpl["name"]]["id"]
        else:
            st, created = client.req("POST", client.plugin_path("/api/owner/templates"), tpl)
            if st == 201 and isinstance(created, dict):
                tpl_ids[tpl["name"]] = created["id"]
                print(f"      - created template: {tpl['name']}")

    def ensure_core_group(name: str, desc: str, g_streams: int, g_tx: int, u_streams: int, u_tx: int) -> int:
        if name in top_groups:
            return int(top_groups[name]["id"])
        st, grp = client.req(
            "POST",
            "/api/v2/admin/access-groups",
            {
                "name": name,
                "description": desc,
                "max_playback_quality": "4k",
                "max_streams": u_streams,
                "max_transcodes": u_tx,
                "group_max_streams": g_streams,
                "group_max_transcodes": g_tx,
                "stream_priority": 100,
                "group_eviction_policy": "shortest_remaining",
                "group_evict_paused_first": True,
                "max_profiles": 4,
                "transcode_allowed": True,
                "audio_transcode_allowed": True,
                "download_allowed": True,
                "download_transcode_allowed": True,
                "requests_allowed": True,
            },
        )
        if st not in (200, 201):
            raise RuntimeError(f"Failed creating core group {name}: {st} {grp}")
        top_groups[name] = grp
        print(f"      - created core Access Group: {name} (#{grp['id']}, {g_streams}S/{g_tx}T)")
        return int(grp["id"])

    def ensure_core_user(username: str, email: str, group_id: int, profile_name: str, allowed_group_ids: set[int] | None = None) -> int:
        if username in users_by_name:
            u = users_by_name[username]
            uid = int(u["id"])
            cur_gid = int(u.get("access_group_id") or 0)
            valid = {group_id} | (allowed_group_ids or set())
            if cur_gid not in valid:
                st_g, u_full, etag = client.req_with_etag("GET", f"/api/v2/admin/users/{uid}")
                if st_g == 200 and isinstance(u_full, dict):
                    st_mv, _, _ = client.req_with_etag(
                        "PUT",
                        f"/api/v2/admin/users/{uid}",
                        {
                            "username": u_full["username"],
                            "email": u_full["email"],
                            "role": u_full.get("role", "user"),
                            "enabled": u_full.get("enabled", True),
                            "access_group_id": str(group_id),
                        },
                        if_match=etag,
                    )
                    if st_mv < 300:
                        print(f"      - moved user {username} to group #{group_id}")
            return uid
        st, u = client.req(
            "POST",
            "/api/v2/admin/users",
            {
                "username": username,
                "email": email,
                "password": "demo1234",
                "role": "user",
                "create_default_profile": True,
                "default_profile_name": profile_name,
                "access_group_id": str(group_id),
            },
        )
        if st not in (200, 201):
            raise RuntimeError(f"Failed creating user {username}: {st} {u}")
        users_by_name[username] = u
        print(f"      - created user: {username} (group #{group_id})")
        return int(u["id"])

    bin_ids: dict[str, str] = {}
    if "Extended Family Bin" in existing_bins:
        bin_ids["Extended Family Bin"] = existing_bins["Extended Family Bin"]["id"]

    # Bin #2: Smith Household Bin
    smith_gid = int(top_groups["Friends"]["id"]) if "Friends" in top_groups else ensure_core_group(
        "Smith Household", "Plan B hosted household pool", 5, 2, 2, 1
    )
    _, all_grps_res = client.req("GET", "/api/v2/admin/access-groups")
    smith_sub_ids = {
        int(g["id"]) for g in (all_grps_res.get("items") or [])
        if str(g.get("parent_group_id") or "") == str(smith_gid)
    } if isinstance(all_grps_res, dict) else set()
    alex_id = ensure_core_user("alex", "alex@smith.example", smith_gid, "Alex", smith_sub_ids)
    ensure_core_user("jordan", "jordan@smith.example", smith_gid, "Jordan", smith_sub_ids)
    ensure_core_user("taylor", "taylor@smith.example", smith_gid, "Taylor", smith_sub_ids)
    ensure_core_user("casey", "casey@smith.example", smith_gid, "Casey", smith_sub_ids)

    if "Smith Household Bin" in existing_bins:
        bin_ids["Smith Household Bin"] = existing_bins["Smith Household Bin"]["id"]
    else:
        st, p2 = client.req(
            "POST",
            client.plugin_path("/api/owner/bins"),
            {
                "template_id": tpl_ids.get("Plan B — Standard Household (5S / 2T)", ""),
                "name": "Smith Household Bin",
                "description": "Hosted Plan B household pool connecting remotely from Austin & Denver.",
                "access_group_id": smith_gid,
                "manager_user_ids": [alex_id],
                "max_accounts": 6,
                "budget_mode": "oversubscribed",
                "allow_sub_bins": True,
                "allow_shared_collections": True,
                "allow_home_layout": True,
                "allow_stop_streams": True,
                "allow_request_moderation": True,
                "allow_insights": True,
                "auto_apply_home_layout": True,
                "dormant_auto_disable_days": 60,
            },
        )
        if st == 201 and isinstance(p2, dict):
            bin_ids["Smith Household Bin"] = p2["id"]
            print(f"      - created Bin: Smith Household Bin ({p2['id']})")

    # Bin #3: College Crew Bin (fresh Plan B group 4S/2T)
    crew_gid = ensure_core_group("College Crew", "Hosted friends pool (4S / 2T)", 4, 2, 2, 1)
    marcus_id = ensure_core_user("marcus", "marcus@crew.example", crew_gid, "Marcus")
    ensure_core_user("priya", "priya@crew.example", crew_gid, "Priya")
    ensure_core_user("devon", "devon@crew.example", crew_gid, "Devon")

    if "College Crew Bin" in existing_bins:
        bin_ids["College Crew Bin"] = existing_bins["College Crew Bin"]["id"]
    else:
        st, p3 = client.req(
            "POST",
            client.plugin_path("/api/owner/bins"),
            {
                "template_id": tpl_ids.get("Plan B — Standard Household (5S / 2T)", ""),
                "name": "College Crew Bin",
                "description": "Remote friends Bin for weekend movie nights and shared sci-fi collections.",
                "access_group_id": crew_gid,
                "manager_user_ids": [marcus_id],
                "max_accounts": 5,
                "budget_mode": "oversubscribed",
                "allow_sub_bins": True,
                "allow_shared_collections": True,
                "allow_home_layout": True,
                "allow_stop_streams": True,
                "allow_request_moderation": True,
                "allow_insights": True,
                "auto_apply_home_layout": False,
                "dormant_auto_disable_days": 60,
            },
        )
        if st == 201 and isinstance(p3, dict):
            bin_ids["College Crew Bin"] = p3["id"]
            print(f"      - created Bin: College Crew Bin ({p3['id']})")

    return bin_ids


def phase3_seed_remote_playback_history(pg_container: str, days: int) -> list[dict[str, Any]]:
    """Generate 90d 100% REMOTE datacenter playback history with binges, drop-offs & Time Control kills."""
    print(f"[3/5] Generating {days} days of 100% REMOTE datacenter playback history (binges, kills, coach, sprawl)...")
    rng = random.Random(20261219)
    now = dt.datetime.now(dt.timezone.utc)

    user_rows = psql(
        pg_container,
        """
        SELECT u.id, u.username, COALESCE(u.access_group_id, 0), p.id, p.name
        FROM users u
        JOIN user_profiles p ON p.user_id = u.id AND p.is_primary = true
        ORDER BY u.id;
        """,
    ).strip().splitlines()
    users: dict[str, dict[str, Any]] = {}
    for line in user_rows:
        if not line:
            continue
        uid_s, uname, gid_s, pid, pname = line.split("\t")
        users[uname] = {"id": int(uid_s), "username": uname, "group_id": int(gid_s), "profile_id": pid, "profile_name": pname}

    media_rows = psql(
        pg_container,
        """
        SELECT mf.id,
               CASE WHEN COALESCE(mf.episode_id, '') <> '' THEN mf.episode_id ELSE mf.content_id END AS item_id,
               CASE WHEN COALESCE(mf.episode_id, '') <> '' THEN 'episode' ELSE 'movie' END AS kind,
               mf.media_folder_id,
               COALESCE(mi.content_rating, ''),
               COALESCE(mi.title, ''),
               COALESCE(e.title, ''),
               COALESCE(e.season_number, 0),
               COALESCE(e.episode_number, 0),
               mf.created_at
        FROM media_files mf
        LEFT JOIN media_items mi ON mi.content_id = mf.content_id
        LEFT JOIN episodes e ON e.content_id = mf.episode_id
        ORDER BY mf.id;
        """,
    ).strip().splitlines()

    catalog: list[dict[str, Any]] = []
    for line in media_rows:
        if not line:
            continue
        mf_id_s, item_id, kind, folder_id_s, rating, title, ep_title, snum_s, enum_s, created_s = line.split("\t")
        created_dt = dt.datetime.fromisoformat(created_s.replace(" ", "T"))
        if created_dt.tzinfo is None:
            created_dt = created_dt.replace(tzinfo=dt.timezone.utc)
        display_title = f"{title} — {ep_title}" if kind == "episode" and ep_title else title
        catalog.append({
            "mf_id": int(mf_id_s),
            "item_id": item_id,
            "kind": kind,
            "folder_id": int(folder_id_s),
            "rating": rating,
            "title": title,
            "ep_title": ep_title,
            "display_title": display_title,
            "season": int(snum_s),
            "episode": int(enum_s),
            "created_at": created_dt,
        })

    kids_catalog = [m for m in catalog if m["folder_id"] == 2 or "Bluey" in m["title"]] or catalog
    adult_catalog = [m for m in catalog if m["folder_id"] in (1, 3)] or catalog
    all_catalog = catalog

    def episodes_of(series_substr: str) -> list[dict[str, Any]]:
        eps = [m for m in catalog if m["kind"] == "episode" and series_substr.lower() in m["title"].lower()]
        eps.sort(key=lambda x: (x["season"], x["episode"]))
        return eps

    bluey_eps = episodes_of("Bluey")
    stranger_eps = episodes_of("Stranger Things")
    office_eps = episodes_of("The Office")

    # 100% REMOTE datacenter connections — realistic residential ISP public IPs per home!
    profiles = {
        # --- Bin 1: Extended Family Bin ---
        "sarah": {
            "pool": all_catalog, "daily_prob": 0.72, "max_per_day": 2,
            "hours": [19, 20, 21, 21, 22, 14, 15, 20],
            "devices": [
                ("dev-sarah-atv", "Apple TV 4K", "tvos", "73.142.18.91", "remote"),
                ("dev-sarah-iphone", "Silo iOS", "ios", "73.142.18.91", "remote"),
            ],
            "transcode_prob": 0.08, "transcode_reasons": [["audio_codec_unsupported"]],
        },
        "david": {
            "pool": adult_catalog, "daily_prob": 0.80, "max_per_day": 3,
            "hours": [18, 19, 20, 21, 22, 23, 0, 1],
            "devices": [
                ("dev-david-atv", "Apple TV 4K", "tvos", "73.142.18.91", "remote"),
                ("dev-david-web", "Chrome Web", "web", "73.142.18.91", "remote"),
            ],
            "transcode_prob": 0.74, "transcode_reasons": [["subtitle_burn_in"], ["subtitle_burn_in"], ["bandwidth_cap"]],
        },
        "grandma": {
            "pool": all_catalog, "daily_prob": 0.56, "max_per_day": 2,
            "hours": [11, 13, 14, 16, 19, 20],
            "devices": [
                ("dev-grandma-roku", "Roku Express", "roku", "98.210.14.22", "remote"),
                ("dev-grandma-ipad", "Silo iPad", "ios", "98.210.14.22", "remote"),
            ],
            "transcode_prob": 0.66, "transcode_reasons": [["video_codec_unsupported"], ["video_codec_unsupported"], ["bandwidth_cap"]],
        },
        "emma": {
            "pool": kids_catalog, "daily_prob": 0.78, "max_per_day": 2,
            "hours": [7, 16, 17, 18, 19, 10, 14],
            "devices": [
                ("dev-emma-ipad", "Silo iPad", "ios", "73.142.18.91", "remote"),
                ("dev-emma-tv", "Kids Room Apple TV", "tvos", "73.142.18.91", "remote"),
            ],
            "transcode_prob": 0.06, "transcode_reasons": [["bandwidth_limit"]],
        },
        "lucas": {
            "pool": kids_catalog, "daily_prob": 0.74, "max_per_day": 3,
            "hours": [7, 8, 16, 17, 18, 19, 11, 15],
            "devices": [
                ("dev-lucas-tab", "Silo Android", "android", "73.142.18.91", "remote"),
                ("dev-lucas-tv", "Kids Room Apple TV", "tvos", "73.142.18.91", "remote"),
            ],
            "transcode_prob": 0.10, "transcode_reasons": [["audio_codec_unsupported"]],
        },
        "mia": {
            "pool": kids_catalog, "daily_prob": 0.55, "max_per_day": 2,
            "hours": [8, 15, 16, 17, 18, 10, 13],
            "devices": [("dev-mia-ipad", "Silo iPad", "ios", "73.142.18.91", "remote")],
            "transcode_prob": 0.05, "transcode_reasons": [["bandwidth_limit"]],
        },
        # --- Bin 2: Smith Household Bin ---
        "alex": {
            "pool": adult_catalog, "daily_prob": 0.68, "max_per_day": 2,
            "hours": [19, 20, 21, 22, 15],
            "devices": [
                ("dev-alex-atv", "Apple TV 4K", "tvos", "174.62.88.14", "remote"),
                ("dev-alex-web", "Safari Web", "web", "174.62.88.14", "remote"),
            ],
            "transcode_prob": 0.22, "transcode_reasons": [["bandwidth_limit"]],
        },
        "jordan": {
            "pool": all_catalog, "daily_prob": 0.62, "max_per_day": 2,
            "hours": [18, 20, 21, 22, 23],
            "devices": [("dev-jordan-shield", "NVIDIA Shield", "androidtv", "174.62.88.14", "remote")],
            "transcode_prob": 0.05, "transcode_reasons": [["audio_codec_unsupported"]],
        },
        "taylor": {
            "pool": all_catalog, "daily_prob": 0.55, "max_per_day": 2,
            "hours": [17, 19, 20, 21],
            "devices": [("dev-taylor-fire", "Fire TV 4K", "androidtv", "68.112.44.90", "remote")],
            "transcode_prob": 0.45, "transcode_reasons": [["subtitle_burn_in"], ["bandwidth_cap"]],
        },
        "casey": {
            "pool": kids_catalog, "daily_prob": 0.50, "max_per_day": 2,
            "hours": [8, 15, 16, 17],
            "devices": [("dev-casey-ipad", "Silo iPad", "ios", "174.62.88.14", "remote")],
            "transcode_prob": 0.08, "transcode_reasons": [["bandwidth_limit"]],
        },
        # --- Bin 3: College Crew Bin ---
        "marcus": {
            "pool": adult_catalog, "daily_prob": 0.65, "max_per_day": 2,
            "hours": [21, 22, 23, 0, 1],
            "devices": [("dev-marcus-web", "Chrome Web", "web", "47.185.31.77", "remote")],
            "transcode_prob": 0.35, "transcode_reasons": [["video_codec_unsupported"], ["bandwidth_cap"]],
        },
        "priya": {
            "pool": adult_catalog, "daily_prob": 0.58, "max_per_day": 2,
            "hours": [19, 20, 21, 22],
            "devices": [("dev-priya-atv", "Apple TV 4K", "tvos", "71.198.54.12", "remote")],
            "transcode_prob": 0.05, "transcode_reasons": [["audio_codec_unsupported"]],
        },
        "devon": {
            "pool": adult_catalog, "daily_prob": 0.52, "max_per_day": 2,
            "hours": [20, 21, 22, 23, 0],
            "devices": [("dev-devon-android", "Silo Android", "android", "24.130.92.61", "remote")],
            "transcode_prob": 0.18, "transcode_reasons": [["bandwidth_limit"]],
        },
    }

    rows_sql: list[str] = []
    correlated_kills: list[dict[str, Any]] = []
    seq = 1

    def add_row(
        uname: str,
        media: dict[str, Any],
        started: dt.datetime,
        played_min: float,
        completed: bool,
        device_id: str,
        client_name: str,
        platform: str,
        client_ip: str,
        stream_loc: str,
        play_method: str,
        reasons: list[str] | None = None,
        paused_sec: float = 0.0,
        end_reason: str = "stopped",
    ) -> tuple[str, dt.datetime]:
        nonlocal seq
        u = users.get(uname)
        if not u:
            return "", started
        sid = f"seed-90d-{seq:05d}"
        seq += 1
        dur_sec = 5400.0 if media["kind"] == "movie" else 1680.0
        played_sec = round(max(120.0, played_min * 60.0), 1)
        if completed:
            dur_sec = max(dur_sec, played_sec)
        ended = started + dt.timedelta(seconds=played_sec + paused_sec)
        if ended > now - dt.timedelta(minutes=2):
            ended = now - dt.timedelta(minutes=2)
            started = ended - dt.timedelta(seconds=played_sec + paused_sec)

        if play_method == "transcode":
            vdec, adec = "transcode", "transcode"
            tvcodec, tres, tbr, hw = "h264", "1080p", 6000, "vaapi"
        elif play_method == "remux":
            vdec, adec = "remux", "direct"
            tvcodec, tres, tbr, hw = None, None, None, None
        else:
            vdec, adec = "direct", "direct"
            tvcodec, tres, tbr, hw = None, None, None, None

        rows_sql.append(
            f"""(
                {sql_str(sid)}, {u['id']}, {sql_str(u['profile_id'])}, {sql_str(u['profile_name'])},
                {sql_str(media['item_id'])}, {media['mf_id']}, {sql_str(play_method)},
                {sql_str(started.isoformat())}, {sql_str(ended.isoformat())},
                {played_sec}, {dur_sec}, {'true' if completed else 'false'},
                {sql_str(client_ip)}::inet, 0, {played_sec}, {round(paused_sec, 1)}, true,
                {sql_str(started.isoformat())}, {sql_str(ended.isoformat())},
                {sql_str(device_id)}, {sql_str(platform)}, {sql_str(client_name)}, '1.4.0',
                {sql_str(vdec)}, {sql_str(adec)}, {sql_str(end_reason)}, {sql_str(ended.isoformat())},
                {sql_str(tvcodec)}, {sql_str(tres)}, {tbr if tbr is not None else 'NULL'},
                {sql_str(hw)}, {sql_text_array(reasons)}, {sql_str(stream_loc)}, true
            )"""
        )
        return sid, ended

    # 1) Historical 90 days across ALL 3 Bins
    for d_ago in range(days - 1, 0, -1):
        day_base = (now - dt.timedelta(days=d_ago)).replace(hour=0, minute=0, second=0, microsecond=0)
        is_weekend = day_base.weekday() >= 5
        for uname, cfg in profiles.items():
            if uname not in users:
                continue
            prob = min(0.92, cfg["daily_prob"] + (0.14 if is_weekend else 0.0))
            if rng.random() > prob:
                continue
            plays = rng.randint(1, cfg["max_per_day"])
            available = [m for m in cfg["pool"] if m["created_at"] <= day_base + dt.timedelta(hours=23)] or cfg["pool"]
            for _ in range(plays):
                media = rng.choice(available)
                hour = rng.choice(cfg["hours"])
                minute = rng.randint(0, 55)
                started = day_base + dt.timedelta(hours=hour, minutes=minute)
                if media["kind"] == "episode":
                    played_min = rng.uniform(18.0, 42.0)
                    completed = played_min >= 22.0
                else:
                    played_min = rng.uniform(40.0, 118.0)
                    completed = played_min >= 80.0
                dev_id, cname, plat, ip, loc = rng.choice(cfg["devices"])
                r = rng.random()
                if r < cfg["transcode_prob"]:
                    pm = "transcode"
                    reasons = rng.choice(cfg["transcode_reasons"])
                elif r < cfg["transcode_prob"] + 0.08:
                    pm = "remux"
                    reasons = ["container_unsupported"]
                else:
                    pm = "direct"
                    reasons = None
                paused_s = rng.uniform(0.0, 240.0) if rng.random() < 0.30 else 0.0
                add_row(uname, media, started, played_min, completed, dev_id, cname, plat, ip, loc, pm, reasons, paused_sec=paused_s)

    # 2) Authentic Back-to-Back Episode Binge Streaks (consecutive episodes <= 10m apart!)
    def add_binge(uname: str, eps: list[dict[str, Any]], start_dt: dt.datetime, count: int, dev: tuple[str, str, str, str, str], pm: str, reasons: list[str] | None, ep_min: float) -> None:
        if not eps or uname not in users:
            return
        cursor = start_dt
        for idx in range(min(count, len(eps))):
            _, ended = add_row(uname, eps[idx], cursor, ep_min, True, dev[0], dev[1], dev[2], dev[3], dev[4], pm, reasons)
            cursor = ended + dt.timedelta(minutes=6)

    # Extended Family Bin binges: lucas 5x Bluey, david 4x Stranger Things, sarah 4x The Office
    add_binge("lucas", bluey_eps, (now - dt.timedelta(days=3)).replace(hour=15, minute=0, second=0, microsecond=0), 5, ("dev-lucas-tab", "Silo Android", "android", "73.142.18.91", "remote"), "direct", None, 22.0)
    add_binge("david", stranger_eps, (now - dt.timedelta(days=4)).replace(hour=20, minute=0, second=0, microsecond=0), 4, ("dev-david-atv", "Apple TV 4K", "tvos", "73.142.18.91", "remote"), "transcode", ["subtitle_burn_in"], 46.0)
    add_binge("sarah", office_eps, (now - dt.timedelta(days=5)).replace(hour=19, minute=30, second=0, microsecond=0), 4, ("dev-sarah-atv", "Apple TV 4K", "tvos", "73.142.18.91", "remote"), "direct", None, 24.0)
    # Smith Household & College Crew binges
    add_binge("alex", stranger_eps, (now - dt.timedelta(days=2)).replace(hour=20, minute=0, second=0, microsecond=0), 4, ("dev-alex-atv", "Apple TV 4K", "tvos", "174.62.88.14", "remote"), "direct", None, 45.0)
    add_binge("marcus", office_eps, (now - dt.timedelta(days=3)).replace(hour=22, minute=0, second=0, microsecond=0), 3, ("dev-marcus-web", "Chrome Web", "web", "47.185.31.77", "remote"), "transcode", ["bandwidth_cap"], 25.0)

    # 3) Early Drop-Offs (<20%) & Buffering Friction
    drop_target = adult_catalog[min(2, len(adult_catalog) - 1)]
    for d_ago, uname, dev, cname, plat, ip in [
        (1, "grandma", "dev-grandma-roku", "Roku Express", "roku", "98.210.14.22"),
        (3, "david", "dev-david-web", "Chrome Web", "web", "73.142.18.91"),
        (5, "grandma", "dev-grandma-roku", "Roku Express", "roku", "98.210.14.22"),
    ]:
        add_row(uname, drop_target, now - dt.timedelta(days=d_ago, hours=5), 7.5, False, dev, cname, plat, ip, "remote", "transcode", ["buffering", "video_codec_unsupported"], paused_sec=540.0)

    # 4) Family Movie Night peak concurrency (4 simultaneous remote streams!)
    movie_night = (now - dt.timedelta(days=2)).replace(hour=20, minute=0, second=0, microsecond=0)
    for idx, (uname, dev, cname, plat, ip, pm, reasons) in enumerate([
        ("sarah", "dev-sarah-atv", "Apple TV 4K", "tvos", "73.142.18.91", "direct", None),
        ("david", "dev-david-atv", "Apple TV 4K", "tvos", "73.142.18.91", "transcode", ["subtitle_burn_in"]),
        ("emma", "dev-emma-ipad", "Silo iPad", "ios", "73.142.18.91", "direct", None),
        ("lucas", "dev-lucas-tab", "Silo Android", "android", "73.142.18.91", "direct", None),
    ]):
        pool = kids_catalog if uname in ("emma", "lucas") else adult_catalog
        add_row(uname, pool[idx % len(pool)], movie_night + dt.timedelta(minutes=idx * 4), 52.0, True, dev, cname, plat, ip, "remote", pm, reasons)

    # 5) Password-Sharing trigger (#8): david simultaneous multi-IP yesterday
    overlap_start = now - dt.timedelta(hours=18)
    add_row("david", adult_catalog[0], overlap_start, 55.0, True, "dev-david-atv", "Apple TV 4K", "tvos", "73.142.18.91", "remote", "transcode", ["subtitle_burn_in"])
    add_row("david", adult_catalog[min(1, len(adult_catalog) - 1)], overlap_start + dt.timedelta(minutes=12), 48.0, True, "dev-david-travel-web", "Chrome Web", "web", "172.58.44.203", "remote", "transcode", ["bandwidth_cap"])

    # 6) IP & Device Sprawl trigger (#8): grandma across 5 devices & 4 remote IPs in last 5 days
    for idx, (did, cname, plat, ip, d_ago) in enumerate([
        ("dev-grandma-roku", "Roku Express", "roku", "98.210.14.22", 1),
        ("dev-grandma-fire", "Fire TV Stick", "androidtv", "67.188.90.15", 2),
        ("dev-grandma-ipad", "Silo iPad", "ios", "71.202.45.88", 3),
        ("dev-grandma-samsung", "Samsung Smart TV", "tizen", "24.130.12.71", 4),
        ("dev-grandma-web", "Chrome Web", "web", "98.210.14.22", 5),
    ]):
        add_row("grandma", all_catalog[idx % len(all_catalog)], now - dt.timedelta(days=d_ago, hours=3), 38.0, True, did, cname, plat, ip, "remote", "transcode", ["video_codec_unsupported"])

    # 7) Correlated Time Controls Stopped/Killed Plays + Manual Stop + VIP Preemption!
    # 7a) Yesterday: Schedule curfew stop on emma (Kids School Nights)
    m_sched = kids_catalog[min(1, len(kids_catalog) - 1)]
    _, sched_end = add_row("emma", m_sched, now - dt.timedelta(days=1, hours=4), 24.0, False, "dev-emma-ipad", "Silo iPad", "ios", "73.142.18.91", "remote", "direct", None, end_reason="terminated")
    correlated_kills.append({
        "id": "seed_kill_schedule",
        "timestamp": sched_end.isoformat(),
        "actor_user_id": 0,
        "actor_username": "time-controls",
        "action": "time_control.schedule_stop",
        "target": "emma",
        "detail": f'Rule "Kids School Nights" stopped "{m_sched["display_title"]}" (Viewing hours ended — opens at 7:00 AM.)',
    })

    # 7b) 2 days ago: Manual stop by sarah on david
    m_manual = adult_catalog[min(3, len(adult_catalog) - 1)]
    _, man_end = add_row("david", m_manual, now - dt.timedelta(days=2, hours=2), 21.0, False, "dev-david-web", "Chrome Web", "web", "73.142.18.91", "remote", "transcode", ["subtitle_burn_in"], paused_sec=420.0, end_reason="terminated")
    correlated_kills.append({
        "id": "seed_kill_manual",
        "timestamp": man_end.isoformat(),
        "actor_user_id": users.get("sarah", {}).get("id", 2),
        "actor_username": "sarah",
        "action": "session.stop",
        "target": "david",
        "detail": f'Stopped "{m_manual["display_title"]}" — Freeing transcode slot for family movie night',
    })

    # 7c) 3 days ago: Unmatched core termination (VIP pool preemption!)
    add_row("grandma", adult_catalog[0], now - dt.timedelta(days=3, hours=3), 19.0, False, "dev-grandma-roku", "Roku Express", "roku", "98.210.14.22", "remote", "transcode", ["video_codec_unsupported"], end_reason="terminated")

    # 8) TODAY's calibrated watch time for Time Controls (all remote, safely inside today's America/New_York day!)
    # Family Kids pooled total = 78 + 34 + 72 = 184m (3h 04m vs 3h weekend cap -> lucas's final play crosses limit by +4m!)
    ny_offset = dt.timedelta(hours=-5)
    ny_midnight_utc = (now + ny_offset).replace(hour=0, minute=0, second=0, microsecond=0) - ny_offset
    today_anchor = now - dt.timedelta(minutes=10)
    def today_ts(mins_before_anchor: int) -> dt.datetime:
        cand = today_anchor - dt.timedelta(minutes=mins_before_anchor)
        floor = ny_midnight_utc + dt.timedelta(minutes=5)
        return cand if cand >= floor else floor

    # emma: 78m today (chronologically 1st & 4th)
    add_row("emma", kids_catalog[0], today_ts(145), 40.0, True, "dev-emma-ipad", "Silo iPad", "ios", "73.142.18.91", "remote", "direct")
    # lucas first play: 44m today (chronologically 2nd)
    add_row("lucas", kids_catalog[min(2, len(kids_catalog) - 1)], today_ts(125), 44.0, True, "dev-lucas-tab", "Silo Android", "android", "73.142.18.91", "remote", "direct")
    # mia: 34m today (chronologically 3rd, stopped by Homework Pause freeze!)
    m_freeze = kids_catalog[0]
    _, freeze_end = add_row("mia", m_freeze, today_ts(110), 34.0, False, "dev-mia-ipad", "Silo iPad", "ios", "73.142.18.91", "remote", "direct", end_reason="terminated")
    correlated_kills.append({
        "id": "seed_kill_freeze",
        "timestamp": freeze_end.isoformat(),
        "actor_user_id": 0,
        "actor_username": "time-controls",
        "action": "time_control.freeze_stop",
        "target": "mia",
        "detail": f'Rule "Mia\'s Screen Time" stopped "{m_freeze["display_title"]}" (Playback paused by Bin Manager: Homework Pause)',
    })
    # emma second play: 38m today (chronologically 4th -> cumulative 156m)
    add_row("emma", kids_catalog[min(1, len(kids_catalog) - 1)], today_ts(85), 38.0, True, "dev-emma-ipad", "Silo iPad", "ios", "73.142.18.91", "remote", "direct")
    # lucas final play: 28m today (chronologically 5th -> cumulative 184m, crosses 3h cap by +4m and gets quota_stop!)
    m_quota = kids_catalog[min(3, len(kids_catalog) - 1)]
    _, quota_end = add_row("lucas", m_quota, today_ts(38), 28.0, False, "dev-lucas-tab", "Silo Android", "android", "73.142.18.91", "remote", "direct", end_reason="terminated")
    correlated_kills.append({
        "id": "seed_kill_quota",
        "timestamp": quota_end.isoformat(),
        "actor_user_id": 0,
        "actor_username": "time-controls",
        "action": "time_control.quota_stop",
        "target": "lucas",
        "detail": f'Rule "Kids School Nights" stopped "{m_quota["display_title"]}" (Daily watch limit reached (3h) — resets at midnight.)',
    })
    # david & sarah today (remote)
    add_row("david", adult_catalog[0], today_ts(80), 54.0, True, "dev-david-atv", "Apple TV 4K", "tvos", "73.142.18.91", "remote", "transcode", ["subtitle_burn_in"])
    add_row("sarah", adult_catalog[min(1, len(adult_catalog) - 1)], today_ts(55), 46.0, True, "dev-sarah-atv", "Apple TV 4K", "tvos", "73.142.18.91", "remote", "direct")

    insert_sql = """
    BEGIN;
    DELETE FROM admin_playback_history WHERE session_id LIKE 'seed-90d-%';
    INSERT INTO admin_playback_history (
        session_id, user_id, profile_id, profile_name,
        media_item_id, media_file_id, play_method,
        started_at, ended_at,
        watched_seconds, duration_seconds, completed,
        client_ip, start_position_seconds, played_seconds, paused_seconds, measured,
        measured_since, measured_until,
        device_id, device_platform, client_name, client_version,
        video_decision, audio_decision, end_reason, end_reason_at,
        target_video_codec, target_resolution, target_bitrate_kbps,
        transcode_hw_accel, adaptation_reasons, stream_location, route_facts_recorded
    ) VALUES
    """ + ",\n".join(rows_sql) + ";\nCOMMIT;"

    psql(pg_container, insert_sql)
    print(f"      Inserted {len(rows_sql)} 100%-remote playback entries spanning {days} days across all 3 Bins.")
    return correlated_kills


def phase4_seed_media_requests(pg_container: str) -> None:
    print("[4/5] Seeding realistic Bin media requests (incl. pre-1990 & Keanu Reeves for rich auto-rules)...")
    now = dt.datetime.now(dt.timezone.utc)
    user_rows = psql(
        pg_container,
        "SELECT u.username, u.id, p.id FROM users u JOIN user_profiles p ON p.user_id = u.id AND p.is_primary = true;",
    ).strip().splitlines()
    u_map = {}
    for line in user_rows:
        if not line:
            continue
        uname, uid_s, pid = line.split("\t")
        u_map[uname] = (int(uid_s), pid)

    requests_spec = [
        ("seed-req-01", "movie", 1022789, "Inside Out 2", 2024, "Joy, Sadness, Anger, Fear and Disgust navigate new emotions as Riley enters her teen years.", "/vpnVM9B6NMmQpWeZvzLvDESb2QY.jpg", "pending", "active", "", "emma", 1),
        ("seed-req-02", "series", 95396, "Severance", 2022, "Mark leads a team of office workers whose memories have been surgically divided between work and personal lives.", "/lFf6LLrQjYldcZItzOkGmMMigP7.jpg", "pending", "active", "", "david", 2),
        ("seed-req-03", "movie", 1184918, "The Wild Robot", 2024, "Shipwrecked on an uninhabited island, a robot adapts to the harsh surroundings and bonds with an orphaned gosling.", "/wTnV3PCVW5O92JMrFvvrRcV39RU.jpg", "pending", "active", "", "lucas", 3),
        ("seed-req-08", "movie", 218, "The Terminator", 1984, "In the post-apocalyptic future, reigning tyrannical supercomputers teleport a cyborg assassin back to 1984.", "/qvktm0BHcnmDpul4Hz01GIazWPr.jpg", "pending", "active", "", "david", 1),
        ("seed-req-09", "movie", 245891, "John Wick", 2014, "Ex-hitman John Wick comes out of retirement to track down the gangsters that took everything from him.", "/fZPSd91yGE9fCcCe6OoQr6E3Bev.jpg", "pending", "active", "", "sarah", 2),
        ("seed-req-04", "series", 126308, "Shōgun", 2024, "In Japan in the year 1600, Lord Yoshii Toranaga fights for his life as his enemies unite against him.", "/7O4iVfOMQmdCSxhOg1WnzG1AgYT.jpg", "approved", "active", "", "sarah", 5),
        ("seed-req-05", "movie", 533535, "Deadpool & Wolverine", 2024, "A listless Wade Wilson toils away in civilian life until his homeworld faces an existential threat.", "/8cdWjvZQUExUUTzyp4t6EDMubfO.jpg", "downloading", "active", "", "david", 6),
        ("seed-req-06", "movie", 516729, "Paddington in Peru", 2024, "Paddington travels to Peru to visit his beloved Aunt Lucy at the Home for Retired Bears.", "/1ffZAucqfvQu36x1C49XfOdjuOG.jpg", "completed", "active", "", "grandma", 12),
        ("seed-req-07", "movie", 1034541, "Terrifier 3", 2024, "Art the Clown unleashes chaos on Miles County during Christmas Eve.", "/63xYQj1BwRFielxsBDXvHIJyXVm.jpg", "pending", "declined", "Rated R — outside Family Kids Sub-Bin content rating ceiling", "lucas", 9),
        # Smith Household & College Crew requests
        ("seed-req-10", "movie", 693134, "Dune: Part Two", 2024, "Follow the mythic journey of Paul Atreides as he unites with Chani and the Fremen.", "/1pdfLvkbY9ohJlCjQH2CZjjYVvJ.jpg", "pending", "active", "", "alex", 1),
        ("seed-req-11", "movie", 603, "The Matrix", 1999, "A computer hacker learns about the true nature of his reality.", "/f89U3ADr1oiB1s9GkdPOEpXUk5H.jpg", "pending", "active", "", "marcus", 2),
    ]

    stmts = [
        "BEGIN;",
        "UPDATE request_settings SET requests_enabled = true;",
        "INSERT INTO server_settings (key, value) VALUES ('signup.enabled', 'true') ON CONFLICT (key) DO UPDATE SET value = 'true';",
        "DELETE FROM media_requests WHERE id LIKE 'seed-req-%';",
    ]
    for rid, mtype, tmdb_id, title, year, overview, poster, status, outcome, reason, uname, days_ago in requests_spec:
        if uname not in u_map:
            continue
        uid, pid = u_map[uname]
        created = (now - dt.timedelta(days=days_ago, hours=4)).isoformat()
        approved = sql_str((now - dt.timedelta(days=max(0, days_ago - 1))).isoformat()) if status in ("approved", "downloading", "completed") else "NULL"
        completed = sql_str((now - dt.timedelta(days=max(0, days_ago - 2))).isoformat()) if status == "completed" else "NULL"
        stmts.append(
            f"""INSERT INTO media_requests (
                id, provider, media_type, tmdb_id, title, year, overview, poster_path,
                status, outcome, outcome_reason, requested_by_user_id, requested_by_profile_id,
                created_at, updated_at, approved_at, completed_at, source
            ) VALUES (
                {sql_str(rid)}, 'tmdb', {sql_str(mtype)}, {tmdb_id}, {sql_str(title)}, {year},
                {sql_str(overview)}, {sql_str(poster)}, {sql_str(status)}, {sql_str(outcome)},
                {sql_str(reason)}, {uid}, {sql_str(pid)},
                {sql_str(created)}, {sql_str(created)}, {approved}, {completed}, 'direct'
            ) ON CONFLICT DO NOTHING;"""
        )
    stmts.append("COMMIT;")
    psql(pg_container, "\n".join(stmts))
    print(f"      Seeded {len(requests_spec)} media requests across Bins.")


def phase5_seed_bins_features(
    app_container: str,
    client: SiloClient,
    bin_ids: dict[str, str],
    correlated_kills: list[dict[str, Any]],
) -> None:
    print("[5/5] Seeding Bins features (Invite Codes, Timed Passes, Rich Auto-Rules, Contention & Kill Audits)...")
    bin_id = bin_ids.get("Extended Family Bin")
    if not bin_id:
        _, owner = client.req("GET", client.plugin_path("/api/owner/overview"))
        if not owner.get("bins"):
            return
        bin_id = owner["bins"][0]["id"]

    st, ov = client.req("GET", client.plugin_path(f"/api/bins/{bin_id}/overview"))
    if st != 200:
        return
    parent_id = int(ov["parent_group"]["id"])
    sub_groups = ov.get("sub_groups") or []
    kids_gid = int(sub_groups[0]["id"]) if sub_groups else parent_id
    members = {m["username"]: m for m in (ov.get("members") or [])}

    # 1) Invite codes
    _, inv_view = client.req("GET", client.plugin_path(f"/api/bins/{bin_id}/invites-and-requests"))
    existing_codes = {c["code"] for c in (inv_view.get("invite_codes") or [])} if isinstance(inv_view, dict) else set()
    for code, label, note, gid, uses in [
        ("KIDS-TABLET", "Family Kids Signups", "Auto-assigns to Family Kids Sub-Bin", kids_gid, 2),
        ("FAM-WELCOME", "Extended Family", "Adult relatives signup code", parent_id, 2),
    ]:
        if code not in existing_codes:
            client.req("POST", client.plugin_path(f"/api/bins/{bin_id}/invite-codes"), {
                "code": code, "label": label, "note": note, "access_group_id": gid, "max_uses": uses,
            })

    # 2) Active Timed Passes
    st_p, passes_res = client.req("GET", client.plugin_path(f"/api/bins/{bin_id}/passes"))
    active_labels = {p.get("label") for p in (passes_res.get("items") or []) if p.get("is_active")} if st_p == 200 else set()
    if "emma" in members and "Friday PG-13 Movie Night" not in active_labels:
        emma_uid = int(members["emma"]["id"])
        _, e_profs = client.req("GET", client.plugin_path(f"/api/bins/{bin_id}/members/{emma_uid}/profiles"))
        emma_pid = (e_profs.get("items") or [{}])[0].get("id", "")
        if emma_pid:
            client.req("POST", client.plugin_path(f"/api/bins/{bin_id}/passes"), {
                "user_id": emma_uid, "profile_id": emma_pid, "kind": "title_unlock",
                "label": "Friday PG-13 Movie Night", "reason": "Family Jurassic Park watch night",
                "duration_hours": 24, "title_id": "movie-tmdb-329", "title_name": "Jurassic Park", "title_rating": "PG-13",
            })
    if "mia" in members and "Weekend Travel Boost" not in active_labels:
        client.req("POST", client.plugin_path(f"/api/bins/{bin_id}/passes"), {
            "user_id": int(members["mia"]["id"]), "kind": "policy_boost",
            "label": "Weekend Travel Boost", "reason": "Allow transcoding & offline downloads for trip",
            "duration_hours": 12, "overrides": {"transcode_allowed": True, "download_allowed": True},
        })

    # 3) Rich Metadata Request Auto-Moderation Rules (draft/disabled so Dry-Run Preview shows all matches without draining queue!)
    st_rr, rr = client.req("GET", client.plugin_path(f"/api/bins/{bin_id}/request-rules"))
    existing_rule_names = {r["name"] for r in (rr.get("items") or [])} if st_rr == 200 and isinstance(rr, dict) else set()
    for rule_body in [
        {
            "name": "Always Allow Keanu Reeves",
            "enabled": False,
            "priority": 1,
            "action": "approve",
            "scope_kind": "bin",
            "media_type": "any",
            "include_actors": ["Keanu Reeves"],
            "max_per_week": 0,
        },
        {
            "name": "Block Pre-1990 Archive Titles",
            "enabled": False,
            "priority": 2,
            "action": "decline",
            "scope_kind": "bin",
            "media_type": "any",
            "max_year": 1989,
            "decline_reason": "Titles released before 1990 are not automatically approved in this Bin.",
        },
        {
            "name": "Kids G/PG Family & Animation Auto-Approve",
            "enabled": False,
            "priority": 3,
            "action": "approve",
            "scope_kind": "sub_group",
            "target_group_id": kids_gid,
            "media_type": "movie",
            "include_certifications": ["G", "PG"],
            "include_genres": ["Animation", "Family"],
            "min_rating": 6.5,
            "max_per_week": 3,
        },
    ]:
        if rule_body["name"] not in existing_rule_names:
            st_r, _ = client.req("POST", client.plugin_path(f"/api/bins/{bin_id}/request-rules"), rule_body)
            print(f"      - rich request auto-rule ({rule_body['name']}): HTTP {st_r}")

    # 3b) Also enrich Smith Household Bin & College Crew Bin with a Sub-Bin, Time Control, and Invite Codes
    smith_bin_id = bin_ids.get("Smith Household Bin")
    if smith_bin_id:
        st_s, s_ov = client.req("GET", client.plugin_path(f"/api/bins/{smith_bin_id}/overview"))
        if st_s == 200 and isinstance(s_ov, dict):
            s_parent_id = int(s_ov["parent_group"]["id"])
            s_members = {m["username"]: m for m in (s_ov.get("members") or [])}
            s_subs = {sg["name"]: sg for sg in (s_ov.get("sub_groups") or [])}
            if "Smith Kids" not in s_subs:
                st_sub, created_sub = client.req("POST", client.plugin_path(f"/api/bins/{smith_bin_id}/subbins"), {
                    "name": "Smith Kids",
                    "description": "Kids tablet & living-room ceiling inside Smith Household Bin",
                    "max_streams": 1,
                    "max_transcodes": 1,
                    "group_max_streams": 2,
                    "group_max_transcodes": 1,
                    "stream_priority": 90,
                    "max_playback_quality": "1080p",
                    "transcode_allowed": True,
                    "audio_transcode_allowed": True,
                    "download_allowed": False,
                    "requests_allowed": True,
                })
                if st_sub == 201 and isinstance(created_sub, dict):
                    s_subs["Smith Kids"] = created_sub
                    if "casey" in s_members:
                        client.req("PUT", client.plugin_path(f"/api/bins/{smith_bin_id}/members/{s_members['casey']['id']}"), {
                            "access_group_id": int(created_sub["id"]),
                        })
            _, s_tr = client.req("GET", client.plugin_path(f"/api/bins/{smith_bin_id}/time-controls"))
            existing_s_rules = {r["name"] for r in ((s_tr or {}).get("rules") or [])} if isinstance(s_tr, dict) else set()
            if "Casey's Screen Time" not in existing_s_rules and "casey" in s_members:
                client.req("POST", client.plugin_path(f"/api/bins/{smith_bin_id}/time-controls"), {
                    "name": "Casey's Screen Time",
                    "enabled": True,
                    "timezone": "America/Chicago",
                    "scope_kind": "user",
                    "target_user_id": int(s_members["casey"]["id"]),
                    "daily_limit_minutes": 90,
                    "weekend_limit_minutes": 150,
                    "warn_milestones_minutes": [15, 5, 1],
                    "finish_episode_grace_minutes": 10,
                })
            _, s_inv = client.req("GET", client.plugin_path(f"/api/bins/{smith_bin_id}/invites-and-requests"))
            s_codes = {c["code"] for c in (s_inv.get("invite_codes") or [])} if isinstance(s_inv, dict) else set()
            if "SMITH-FAM" not in s_codes:
                client.req("POST", client.plugin_path(f"/api/bins/{smith_bin_id}/invite-codes"), {
                    "code": "SMITH-FAM", "label": "Smith Household Invite", "note": "Remote family onboarding code", "access_group_id": s_parent_id, "max_uses": 3,
                })

    crew_bin_id = bin_ids.get("College Crew Bin")
    if crew_bin_id:
        st_c, c_ov = client.req("GET", client.plugin_path(f"/api/bins/{crew_bin_id}/overview"))
        if st_c == 200 and isinstance(c_ov, dict):
            c_parent_id = int(c_ov["parent_group"]["id"])
            _, c_inv = client.req("GET", client.plugin_path(f"/api/bins/{crew_bin_id}/invites-and-requests"))
            c_codes = {c["code"] for c in (c_inv.get("invite_codes") or [])} if isinstance(c_inv, dict) else set()
            if "CREW-VIP" not in c_codes:
                client.req("POST", client.plugin_path(f"/api/bins/{crew_bin_id}/invite-codes"), {
                    "code": "CREW-VIP", "label": "College Crew Invite", "note": "Weekend watch-party friends", "access_group_id": c_parent_id, "max_uses": 2,
                })

    # 4) Seed correlated Time Controls kill audits & varied 7d Upgrade Radar contention across all 3 Bins in bins.json!
    raw_json = run_cmd(["podman", "exec", app_container, "cat", "/var/lib/silo/silo-bins/bins.json"])
    state = json.loads(raw_json)
    now = dt.datetime.now(dt.timezone.utc)

    # Remove prior seed_kill_* audit rows and append fresh timestamp-matched ones
    state["audit"] = [a for a in (state.get("audit") or []) if not str(a.get("id", "")).startswith("seed_kill_")]
    for entry in correlated_kills:
        state["audit"].append({
            **entry,
            "bin_id": bin_id,
            "bin_name": "Extended Family Bin",
        })
    state["audit"].sort(key=lambda a: a.get("timestamp", ""))

    # Seed realistic varied Upgrade Radar contention across all 3 Bins (hot / warm / healthy)
    for p in state.get("bins", []):
        pname = p.get("name", "")
        if pname == "Extended Family Bin":
            max_s = max(2, int(ov["parent_group"].get("group_max_streams") or 10))
            max_t = max(1, int(ov["parent_group"].get("group_max_transcodes") or 3))
            p["contention"] = {
                "samples": [
                    {"at": (now - dt.timedelta(days=4, hours=2)).isoformat(), "active_streams": max_s, "active_transcodes": max(1, max_t - 1), "stream_full": True, "transcode_full": False},
                    {"at": (now - dt.timedelta(days=2, hours=3)).isoformat(), "active_streams": max_s, "active_transcodes": max_t, "stream_full": True, "transcode_full": True},
                    {"at": (now - dt.timedelta(hours=14)).isoformat(), "active_streams": max_s, "active_transcodes": max_t, "stream_full": True, "transcode_full": True},
                ],
                "peak_streams_7d": max_s,
                "peak_transcodes_7d": max_t,
                "last_saturated_at": (now - dt.timedelta(hours=14)).isoformat(),
            }
        elif pname == "Smith Household Bin":
            p["contention"] = {
                "samples": [
                    {"at": (now - dt.timedelta(days=2, hours=1)).isoformat(), "active_streams": 4, "active_transcodes": 1, "stream_full": False, "transcode_full": False},
                ],
                "peak_streams_7d": 4,
                "peak_transcodes_7d": 1,
            }
        elif pname == "College Crew Bin":
            p["contention"] = {
                "samples": [],
                "peak_streams_7d": 2,
                "peak_transcodes_7d": 1,
            }

    run_cmd(
        ["podman", "exec", "-i", app_container, "sh", "-c", "cat > /var/lib/silo/silo-bins/bins.json.tmp && mv /var/lib/silo/silo-bins/bins.json.tmp /var/lib/silo/silo-bins/bins.json"],
        stdin_text=json.dumps(state, indent=2),
    )
    print("      - seeded correlated Time Controls kill audit rows + 3-Bin Upgrade Radar contention samples.")


def main() -> int:
    parser = argparse.ArgumentParser(description="Seed 90 days of multi-Bin remote datacenter demo data into Silo + Silo Bins.")
    parser.add_argument("--days", type=int, default=90, help="Days of history to generate (default: 90)")
    parser.add_argument("--base-url", default="http://localhost:8090", help="Silo base URL")
    parser.add_argument("--app-container", default="silo-demo-app", help="Silo app podman container name")
    parser.add_argument("--pg-container", default="silo-demo-pg", help="Silo Postgres podman container name")
    parser.add_argument("--install-id", type=int, default=5, help="silo-bins plugin installation ID")
    parser.add_argument("--username", default="test", help="Silo admin username")
    parser.add_argument("--password", default="test1234", help="Silo admin password")
    parser.add_argument("--skip-media-scan", action="store_true", help="Skip adding new files & running library scan")
    args = parser.parse_args()

    client = SiloClient(args.base_url, args.install_id)
    client.login(args.username, args.password)

    phase1_seed_media_and_stagger_dates(args.app_container, args.pg_container, client, args.days, args.skip_media_scan)
    bin_ids = phase2_ensure_multi_bins(client)
    correlated_kills = phase3_seed_remote_playback_history(args.pg_container, args.days)
    phase4_seed_media_requests(args.pg_container)
    phase5_seed_bins_features(args.app_container, client, bin_ids, correlated_kills)

    print("\nDone! Multi-Bin 90-day remote datacenter demo dataset seeded cleanly.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
