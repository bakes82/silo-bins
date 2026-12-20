# Public showcase

The static `docs/` site is published from `main` at
https://bakes82.github.io/silo-bins/. It has no authentication, analytics, or runtime
connection to Silo. GitHub Pages serves the images, video, captions, and scripts.

The gallery contains 80 views captured directly from the running seeded Silo demo,
plus 189 readable section captures. It includes Owner Setup, every Bin workspace
route and sub-tab, My Bin, dialogs, and wizard steps. These are examples of the
interface, not every possible permission, validation, or error state.

The demo runs at `http://localhost:8090` in `silo-demo-app`, with PostgreSQL and
Redis companions. `scripts/seed_demo.py` documents the existing multi-household,
90-day dataset. The deployed plugin installation used for these captures is 6.
The capture script reads the real APIs; it does not substitute fixture responses.
Two expired example passes were renewed through the demo API before this capture.

The gallery links each complete page and its separate section images. Long dialogs
are expanded for the complete image; section images preserve their normal viewport
and scroll positions. Thumbnails use `object-fit: contain` so they do not hide the
bottom of the page. The viewer's section selector provides larger, readable views
of content below the fold. All complete image links also work without JavaScript.

## Capture the seeded environment

Use Node 24, the installed frontend dependencies, and Playwright Chromium. Provide
the demo credentials through the environment; authentication tokens stay in memory.
The owner account must administer the seeded Bins; the member account should be a
seeded family member such as Emma. `CHROMIUM_EXECUTABLE_PATH` can select an existing
Chromium binary. `DEMO_ORIGIN` and `DEMO_INSTALLATION` override the defaults.

```bash
# Set DEMO_USER, DEMO_PASSWORD, DEMO_MEMBER_USER, DEMO_MEMBER_PASSWORD locally.
cd web
node tests/capture-demo.mjs
cd ..
python3 scripts/showcase/build-gallery.py
cd web
node tests/check-gallery.mjs
```

The script fails on browser exceptions and failed plugin API responses. It writes
`docs/gallery.json` and the complete/section PNGs. `GALLERY_ONLY='pattern'` recaptures
matching IDs and merges them into the manifest. `--explore` lists available controls
without writing images. The older fixture-based scripts remain available for offline
UI development; they are not the source of the public showcase.

## Render the 3:32 film

The film contains 25 UI shots held still for eight seconds each, plus opening and
closing cards. It is 1920×1080 at 24 fps, H.264/AAC, with fast-start metadata. There
are no pans, zooms, animated cursors, transition effects between UI shots, or sound
effects. Only the opening and closing cards fade. `music.py` creates an original
instrumental bed; no clicks, whooshes, chimes, or old promo audio are mixed in.

```bash
cd web
# A shorter viewport produces readable 1440×720 frames for the 1080p film.
# GALLERY_ONLY may restrict this pass to the screen IDs in storyboard.json.
DEMO_VIDEO=1 node tests/capture-demo.mjs
node tests/render-tour-frames.mjs
cd ..
# Requires FFmpeg and Python with NumPy.
bash scripts/showcase/render-promo.sh
cd web
node tests/check-showcase.mjs
```

`storyboard.json` selects the section used for each shot and defines its caption and
hold duration. The frame renderer creates `docs/tour.json`, caption/chapter tracks,
and the poster. Production frames and the WAV stay under ignored
`dist/showcase-film/`. Refresh the landing page's chapter buttons and duration when
changing the storyboard. The MP4 URL carries a version query to avoid an old cached
video after publication.

The checks exercise four viewport sizes, gallery search and role filters, complete
page/section switching, keyboard controls, focus restoration, no-JavaScript access,
all image responses, terminology controls, video duration, playback, and chapter
seeking. To verify the deployed gallery:

```bash
cd web
SHOWCASE_URL=https://bakes82.github.io/silo-bins/ node tests/check-gallery.mjs
```

## Artwork and prompts

Created with the built-in **imagegen** tool. Original outputs were copied into the
repository, preserving the local promo assets. The artwork contains no embedded
feature names: the site and film supply the exact current names as rendered text.

**`docs/assets/connected-households.png`** — final prompt:

> Use case: ads-marketing. Asset type: landscape hero artwork for the Silo Bins open-source project showcase on GitHub Pages. Use the provided image ONLY as a reference for its beautiful miniature architectural diorama craft, warm windows, tactile realistic materials and connected households. Create a NEW wide 16:9 composition: an elegant small central server building with a subtle cylindrical grain-silo form, connected by delicate amber light trails to three separate cozy miniature homes, each on its own sculpted island. Dark ink-blue studio background, warm amber interior lighting, a few softly glowing green garden details, polished editorial product photography of a handcrafted architectural model. One home has a tiny cinema room; another a small garden and a lit tablet. Main scene centered with comfortable breathing room. Rich but restrained, premium, welcoming. No text, no letters, no interface panels, no logos, no watermark. The website will place all current names as accessible HTML, so artwork must contain no legacy or invented labels. Full bleed landscape image.

Style reference: the existing local promo's `html-movie/art/KF-10-bins.jpg`.

**`docs/assets/movie-night.png`** — final prompt:

> Use case: ads-marketing. Asset type: wide landscape feature artwork for Silo Bins GitHub Pages showcase, companion to the provided miniature neighborhood artwork. Create a NEW intimate cutaway miniature home cinema diorama, a cozy sofa facing a softly glowing screen showing only a simple landscape, a side table with two plain golden admission tickets and a small analog clock, subtle wooden crate containing blank media sleeves on the floor. Warm amber lamps, sage-green upholstery, handcrafted tactile materials, beautiful architectural-model photography, dark ink-blue studio environment, gentle cinematic depth of field. Intended themes are Gate Hours, Group Gate Pass, and Crates: a household enjoying its own viewing routine. Focus on the room, no people required. Balanced landscape 16:9 composition, premium and welcoming rather than childish. Do not include ANY text, labels, logos, interface screens, watermarks, or legible writing. Current feature names will be overlaid as accessible HTML.

Style reference: the newly generated `connected-households.png`.
