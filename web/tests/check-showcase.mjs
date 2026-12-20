import assert from "node:assert/strict";
import { mkdir } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import { createServer } from "vite";
import { chromium } from "playwright";

const root = fileURLToPath(new URL("../../", import.meta.url));
const output = `${root}dist/showcase-checks`;
await mkdir(output, { recursive: true });
const server = await createServer({ root, cacheDir: `${root}web/node_modules/.vite-showcase`, configFile: false, optimizeDeps: { noDiscovery: true, entries: [] }, server: { host: "127.0.0.1", port: 0 } });
await server.listen();
const base = `http://127.0.0.1:${server.httpServer.address().port}`;
const browser = await chromium.launch({ ...(process.env.CHROMIUM_EXECUTABLE_PATH ? { executablePath: process.env.CHROMIUM_EXECUTABLE_PATH } : {}) });
try {
  const page = await browser.newPage({ viewport: { width: 1280, height: 720 } });
  for (let i = 0; i < 5; i++) {
    await page.goto(`${base}/scripts/showcase/promo.html?scene=${i}`);
    await page.evaluate(async () => { await document.fonts.ready; await Promise.all([...document.images].filter(i => i.getAttribute("src")).map(i => i.decode())); });
    await page.screenshot({ path: `${output}/scene-${i}.png` });
    if (i === 0) await page.screenshot({ path: `${root}docs/assets/promo-poster.png` });
  }
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  for (const width of [1440, 768, 390, 320]) {
    await page.setViewportSize({ width, height: 1000 });
    await page.goto(`${base}/docs/`);
    await page.evaluate(() => document.fonts.ready);
    assert.equal(await page.title(), "Silo Bins — Your server. Their space.");
    assert.equal(await page.locator("h1").count(), 1);
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), `Horizontal overflow at ${width}px: ${await page.evaluate(() => [...document.querySelectorAll('body *')].filter(el => el.getBoundingClientRect().right > innerWidth).map(el => el.className || el.tagName).join(', '))}`);
    await page.getByRole("button", { name: "Generic", exact: true }).click();
    assert.equal(await page.locator('[data-term="manager"]').textContent(), "Bin Manager");
    assert.equal(await page.locator('[data-term="hours"]').textContent(), "Schedules & Limits");
    await page.getByRole("button", { name: "Silo Farm", exact: true }).click();
    assert.equal(await page.locator('[data-term="manager"]').textContent(), "Bin Steward");
    await page.getByRole("tab", { name: /A pass for tonight/ }).click();
    assert.equal(await page.locator("#panel-pass").isVisible(), true);
    assert.equal(await page.locator("#panel-home").isVisible(), false);
    await page.keyboard.press("ArrowLeft");
    assert.equal(await page.locator("#panel-home").isVisible(), true);
    for (const href of await page.locator('a[href^="#"]').evaluateAll(links => links.map(link => link.getAttribute("href")))) {
      assert.equal(await page.locator(href).count(), 1, `Missing anchor ${href}`);
    }
    await page.evaluate(() => window.scrollTo(0, 0));
    await page.screenshot({ path: `${output}/page-${width}.png`, fullPage: true });
    console.log(`PASS: ${width}px layout, terminology controls, keyboard tabs, anchors`);
  }
  await page.emulateMedia({ reducedMotion: "reduce" });
  assert.equal(await page.evaluate(() => getComputedStyle(document.documentElement).scrollBehavior), "auto");
  if (!process.argv.includes("--frames-only")) {
    const paths = await page.locator("img[src], video source[src], video track[src], link[rel=stylesheet], script[src]").evaluateAll(items => items.map(item => item.src || item.href));
    for (const path of paths) assert.equal((await page.request.get(path)).status(), 200, path);
    await page.locator("video").evaluate(video => { video.preload = "metadata"; video.load(); });
    await page.waitForFunction(() => document.querySelector("video").readyState >= 1);
    const duration = await page.locator("video").evaluate(video => video.duration);
    assert.ok(duration >= 29.9 && duration <= 30.1, `Promo duration ${duration}`);
    await page.locator("video").evaluate(async video => { video.muted = true; await video.play(); });
    await page.waitForFunction(() => document.querySelector("video").currentTime > 0.1);
    console.log("PASS: all local assets, captions, 30-second video metadata and playback");
  }
  assert.deepEqual(errors, []);
  console.log("PASS: reduced motion and no browser exceptions");
} finally {
  await browser.close();
  await server.close();
}
