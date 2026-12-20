# Public showcase

The GitHub Pages site is the static `docs/` directory, published from `main` at
https://bakes82.github.io/silo-bins/. It has no runtime dependencies, analytics,
authentication, or connections to a running Silo installation. `.nojekyll` keeps
GitHub Pages from transforming the assets.

The feature names match the Silo Farm and Generic presets in
`web/src/lib/terminology.tsx`. The screenshots render the real application against
fictional data in `web/tests/fixtures/showcase.tsx`; they contain no live user data.
The complete gallery uses `web/tests/fixtures/showcase-gallery.tsx`, covering the
owner sections, every workspace route and sub-tab, My Bin, and configuration
dialogs including the multi-step wizards. These are sample interface states, not
an exhaustive set of every permission, validation, or error state.

The gallery is linked from the landing page and README at
https://bakes82.github.io/silo-bins/screenshots.html. Its HTML includes every image
link even without JavaScript. JavaScript adds role filters, search, and a keyboard
accessible full-size viewer. Images load lazily; mobile viewers can scroll the
full-size image horizontally to keep UI text readable.

## Refresh screenshots and validate

With Node 24 and the frontend dependencies installed:

```bash
cd web
npx playwright install --with-deps chromium
node tests/capture-showcase.mjs
node tests/capture-gallery.mjs
cd ..
python3 scripts/showcase/build-gallery.py
cd web
node tests/check-gallery.mjs
node tests/check-showcase.mjs --frames-only
```

The checks exercise 1440, 768, 390, and 320 pixel layouts, keyboard-operable tabs,
terminology switching, reduced motion, and anchor targets. They save page
screenshots and five promo frames to ignored `dist/showcase-checks/`.
`CHROMIUM_EXECUTABLE_PATH` can point to an existing Playwright Chromium binary.
Gallery captures reject unmocked API calls and browser exceptions. The ordered
capture plan lives in `capture-gallery.mjs`; successful captures produce
`docs/gallery.json`, which is the source for the static gallery builder. Use
`GALLERY_ONLY='pattern'` to recapture matching screen IDs without rewriting the
complete manifest, or `--explore` to inspect available controls without capturing.
After publishing, `SHOWCASE_URL=https://bakes82.github.io/silo-bins/ node
tests/check-gallery.mjs` checks the live gallery and all image responses.

Render the 30-second promo from those frames using FFmpeg:

```bash
bash scripts/showcase/render-promo.sh /path/to/soundtrack.wav
cd web
node tests/check-showcase.mjs
npm run typecheck
npm run test:ui
```

The final check additionally verifies assets, captions, video duration and actual
browser playback. The rendered MP4 is H.264/AAC, 1280×720, 24 fps with fast-start
metadata. `docs/assets/showcase.vtt` and the page transcript describe the scenes.
All scenes hold still between brief fades. Do not pan, zoom, or rescale the UI
captures during a shot; moving small interface text makes it shimmer and harder
to read.
The initial soundtrack reuses the project's existing synthesized promo music
from local `promo-video/html-movie/soundtrack.wav`. That local production source is
not required to serve the site. Supply the original or replacement music when
re-rendering. The self-hosted Plus Jakarta Sans license is beside the font asset.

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
