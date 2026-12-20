import assert from 'node:assert/strict';
import { readFile, mkdir } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { createServer } from 'vite';
import { chromium } from 'playwright';

const entries = JSON.parse(await readFile(new URL('../../docs/gallery.json', import.meta.url), 'utf8'));
const server = process.env.SHOWCASE_URL ? null : await createServer({ root: fileURLToPath(new URL('../../', import.meta.url)), configFile: false, optimizeDeps: { noDiscovery: true, entries: [] }, cacheDir: fileURLToPath(new URL('../node_modules/.vite-showcase', import.meta.url)), server: { host: '127.0.0.1', port: 0 } });
await server?.listen();
const base = process.env.SHOWCASE_URL || `http://127.0.0.1:${server.httpServer.address().port}/docs/`;
const browser = await chromium.launch({ ...(process.env.CHROMIUM_EXECUTABLE_PATH ? { executablePath: process.env.CHROMIUM_EXECUTABLE_PATH } : {}) });
const output = fileURLToPath(new URL('../../dist/showcase-checks/', import.meta.url));
await mkdir(output, { recursive: true });
try {
  for (const width of [1440, 768, 390, 320]) {
    const page = await browser.newPage({ viewport: { width, height: 1000 } });
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    await page.goto(`${base}screenshots.html`);
    await page.locator('.gallery-tools').waitFor();
    assert.equal(await page.locator('.gallery-card').count(), entries.length);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, `Overflow at ${width}px`);
    for (const category of ['Owner', 'Workspace', 'Member']) {
      await page.locator(`[data-filter="${category}"]`).click();
      assert.equal(await page.locator('.gallery-card:visible').count(), entries.filter(entry => entry.category === category).length);
    }
    await page.locator('[data-filter="All"]').click();
    await page.getByRole('searchbox').fill('Gate Hours');
    assert.ok(await page.locator('.gallery-card:visible').count() >= 4);
    await page.locator('.gallery-card:visible').first().click();
    await page.waitForFunction(() => document.getElementById('viewer-image').naturalWidth > 0);
    assert.equal(await page.locator('#image-viewer').evaluate(el => el.open), true);
    const first = await page.locator('#viewer-title').textContent();
    const section = page.locator('#viewer-section');
    await section.selectOption('0');
    assert.ok((await page.locator('#viewer-image').getAttribute('src')).includes('/assets/sections/'));
    await page.getByRole('button', {name:'Complete page',exact:true}).click();
    assert.ok((await page.locator('#viewer-image').getAttribute('src')).includes('/assets/screenshots/'));
    await page.keyboard.press('ArrowRight');
    assert.notEqual(await page.locator('#viewer-title').textContent(), first);
    await page.keyboard.press('ArrowLeft');
    assert.equal(await page.locator('#viewer-title').textContent(), first);
    await page.keyboard.press('Escape');
    assert.equal(await page.locator('#image-viewer').evaluate(el => el.open), false);
    assert.equal(await page.locator('.gallery-card:visible').first().evaluate(el => el === document.activeElement), true);
    await page.getByRole('searchbox').fill('no-matching-screen');
    assert.equal(await page.locator('#gallery-empty').isVisible(), true);
    await page.getByRole('searchbox').fill('');
    await page.evaluate(() => scrollTo(0, 0));
    await page.screenshot({ path: `${output}gallery-${width}.png` });
    assert.deepEqual(errors, []);
    await page.close();
  }
  const request = await browser.newContext();
  for (const entry of entries) {
    assert.equal(entry.source, 'seeded-demo', entry.id);
    assert.ok(entry.sections.length, entry.id);
    for (const src of [entry.src, ...entry.sections.map(section=>section.src)]) {
      const response = await request.request.get(new URL(src, base).href);
      assert.equal(response.status(), 200, src);
      assert.ok(response.headers()['content-type'].startsWith('image/png'), src);
      assert.ok((await response.body()).length > 10000, src);
    }
  }
  const noJS = await browser.newPage({ javaScriptEnabled: false });
  await noJS.goto(`${base}screenshots.html`);
  assert.equal(await noJS.locator('.gallery-card:visible').count(), entries.length);
  assert.ok(await noJS.locator('.gallery-card').first().getAttribute('href'));
  console.log(`Gallery passed: ${entries.length} seeded demo views, ${entries.reduce((n,entry)=>n+entry.sections.length,0)} readable sections, 4 viewport sizes, filters, search, section switching, keyboard viewer, focus restoration, and no-JavaScript access. ${base}`);
} finally { await browser.close(); await server?.close(); }
