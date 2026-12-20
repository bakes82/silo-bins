#!/usr/bin/env python3
"""Build the static, no-JavaScript-friendly gallery from verified captures."""
import html
import json
from pathlib import Path

root = Path(__file__).resolve().parents[2]
entries = json.loads((root / 'docs/gallery.json').read_text())
cards = []
for entry in entries:
    title, category, src, identifier = (html.escape(entry[key], quote=True) for key in ('title', 'category', 'src', 'id'))
    sections = html.escape(json.dumps(entry.get('sections', [])), quote=True)
    count = len(entry.get('sections', []))
    detail = f"Complete page + {count} readable sections" if count > 1 else "Complete screen"
    cards.append(f'''<a class="gallery-card" id="{identifier}" href="{src}" data-category="{category}" data-title="{title}" data-sections="{sections}">
      <div class="gallery-thumb"><img src="{src}" loading="lazy" width="1440" height="1100" alt="Silo Bins: {title}. Seeded demo data."></div>
      <div class="gallery-caption"><span>{category}</span><h2>{title}</h2><p>{detail} · Open <span aria-hidden="true">↗</span></p></div>
    </a>''')

(root / 'docs/screenshots.html').write_text('''<!doctype html>
<html lang="en"><head>
  <meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
  <meta name="theme-color" content="#101913">
  <title>Silo Bins — Interface gallery</title>
  <meta name="description" content="Explore the Silo Bins interface: owner setup, household management, My Bin, and configuration dialogs. Real UI with seeded demo data.">
  <link rel="canonical" href="https://bakes82.github.io/silo-bins/screenshots.html">
  <link rel="icon" type="image/svg+xml" href="assets/mark.svg">
  <link rel="stylesheet" href="style.css"><link rel="stylesheet" href="gallery.css">
  <script src="gallery.js" defer></script>
</head><body>
  <a class="skip" href="#main">Skip to screenshots</a>
  <header class="header wrap"><a class="brand" href="./"><img src="assets/mark.svg" width="34" height="34" alt=""><span>Silo <strong>Bins</strong></span></a><a class="repo-link" href="./">← Back to the showcase</a></header>
  <main id="main" class="wrap gallery-main">
    <p class="eyebrow">The interface, at your own pace</p>
    <h1>Every corner of <em>your Bin.</em></h1>
    <p class="gallery-intro">Browse owner setup, the household workspace, My Bin, and the dialogs behind everyday actions. Captured from the running Silo demo: three households, seeded members, media, requests, and playback history. Each view includes the complete page and readable section captures, including the content below the fold.</p>
    <div class="gallery-tools" hidden>
      <div class="gallery-filters" role="group" aria-label="Filter screenshots">
        <button data-filter="All" aria-pressed="true">All screens</button><button data-filter="Owner" aria-pressed="false">Owner</button><button data-filter="Workspace" aria-pressed="false">Workspace</button><button data-filter="Member" aria-pressed="false">My Bin</button>
      </div>
      <label class="gallery-search">Find a screen<input type="search" placeholder="Try Gate Hours, devices, Crates…" autocomplete="off"></label>
    </div>
    <p id="gallery-count" aria-live="polite">''' + str(len(entries)) + ''' screenshots</p>
    <div class="gallery-grid">''' + '\n'.join(cards) + '''</div>
    <p id="gallery-empty" hidden>No screens match. Try another name or choose All screens.</p>
  </main>
  <dialog id="image-viewer" aria-labelledby="viewer-title">
    <div class="viewer-toolbar"><div><p id="viewer-category"></p><h2 id="viewer-title"></h2></div><a id="viewer-original" target="_blank" rel="noopener">Full-resolution image ↗</a><button id="viewer-close" aria-label="Close screenshot">✕</button></div>
    <div class="viewer-sections"><button id="viewer-full" aria-pressed="true">Complete page</button><label>Readable section <select id="viewer-section"><option value="">Choose a section…</option></select></label><span id="viewer-section-note"></span></div>
    <div class="viewer-image"><img id="viewer-image" alt=""></div>
    <div class="viewer-navigation"><button id="viewer-prev">← Previous</button><p id="viewer-position" aria-live="polite"></p><button id="viewer-next">Next →</button></div>
  </dialog>
  <footer class="wrap"><a class="brand" href="./">Silo <strong>Bins</strong></a><p>Real UI · Seeded demo data</p><div><a href="./">Showcase</a><a href="https://github.com/bakes82/silo-bins">Source</a></div></footer>
</body></html>
''')
print(f'Built gallery with {len(entries)} screenshots.')
