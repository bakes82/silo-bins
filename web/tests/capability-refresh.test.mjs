import assert from "node:assert/strict";
import { mkdir } from "node:fs/promises";
import { after, before, test } from "node:test";
import { fileURLToPath } from "node:url";
import { createServer } from "vite";
import { chromium } from "playwright";

let server, browser, baseURL;
before(async () => {
  server = await createServer({
    root: fileURLToPath(new URL("../", import.meta.url)),
    server: { host: "127.0.0.1", port: 0 },
  });
  await server.listen();
  baseURL = `http://127.0.0.1:${server.httpServer.address().port}`;
  browser = await chromium.launch({
    ...(process.env.CHROMIUM_EXECUTABLE_PATH
      ? { executablePath: process.env.CHROMIUM_EXECUTABLE_PATH }
      : {}),
  });
});
after(async () => {
  await browser?.close();
  await server?.close();
});
async function fixture(clock = false) {
  const page = await browser.newPage({ viewport: { width: 900, height: 700 } });
  if (clock) await page.clock.install();
  page.setDefaultTimeout(3000);
  await page.route("**/api/**", (route) =>
    route.fulfill({
      status: 403,
      contentType: "application/json",
      body: '{"error":"permission removed"}',
    }),
  );
  await page.goto(`${baseURL}/tests/fixtures/capability-refresh.html`);
  await page.getByTestId("catalog").waitFor();
  return page;
}
async function paints(page) {
  await page.evaluate(
    () =>
      new Promise((resolve) => {
        let left = 10;
        const next = () => (--left ? requestAnimationFrame(next) : resolve());
        requestAnimationFrame(next);
      }),
  );
}

test("Fresh Harvest needs catalog access while title passes also need profiles", async () => {
  const page = await fixture();
  try {
    if (process.env.BINS_PERMISSION_EVIDENCE) {
      await mkdir(process.env.BINS_PERMISSION_EVIDENCE, { recursive: true });
      await page.screenshot({
        path: `${process.env.BINS_PERMISSION_EVIDENCE}/fresh-harvest.png`,
        fullPage: true,
      });
    }
    assert.equal(await page.getByText("Fresh Harvest", { exact: true }).count(), 1);
    assert.equal(await page.getByRole("button", { name: "Ask for Gate Pass" }).count(), 0);
    await page.evaluate(() =>
      window.capabilityFixture.setCapabilities({
        ...window.capabilityFixture.state.next,
        profiles: true,
      }),
    );
    await page.getByRole("button", { name: "Ask for Gate Pass" }).waitFor();
    await page.evaluate(() =>
      window.capabilityFixture.setCapabilities({
        ...window.capabilityFixture.state.next,
        profiles: true,
        catalog_read: false,
      }),
    );
    await page.waitForFunction(
      () => document.querySelector('[data-testid="catalog"]').textContent === "false",
    );
    assert.equal(await page.getByText("Fresh Harvest", { exact: true }).count(), 0);
    assert.equal(await page.getByRole("button", { name: "Ask for Gate Pass" }).count(), 0);
  } finally {
    await page.close();
  }
});

test("focus and polling refresh grants on an already open page", async () => {
  const page = await fixture(true);
  try {
    await page.evaluate(() => {
      window.capabilityFixture.state.next.catalog_read = false;
      window.dispatchEvent(new Event("focus"));
    });
    await page.clock.runFor(100);
    assert.equal(await page.getByTestId("catalog").textContent(), "false");
    await page.evaluate(() => {
      window.capabilityFixture.state.next.catalog_read = true;
    });
    await page.clock.runFor(60_000);
    assert.equal(await page.getByTestId("catalog").textContent(), "true");
  } finally {
    await page.close();
  }
});

test("403 bursts refresh once without replaying requests or recursive capability failures", async () => {
  const page = await fixture();
  let deniedRequests = 0;
  page.on("request", (request) => {
    if (request.url().endsWith("/api/fixture-denied")) deniedRequests++;
  });
  try {
    await page.evaluate(async () => {
      window.capabilityFixture.state.forbidden = true;
      await Promise.all(
        Array.from({ length: 5 }, () => window.capabilityFixture.forbiddenRequest()),
      );
    });
    await paints(page);
    assert.equal(await page.evaluate(() => window.capabilityFixture.state.calls), 1);
    assert.equal(deniedRequests, 5);
    await page.evaluate(() => window.capabilityFixture.forbiddenRequest());
    await paints(page);
    assert.equal(await page.evaluate(() => window.capabilityFixture.state.calls), 1);
    assert.equal(deniedRequests, 6);
  } finally {
    await page.close();
  }
});

test("explicit owner refresh wins over an older in-flight bootstrap", async () => {
  const page = await fixture();
  try {
    await page.evaluate(() => {
      window.capabilityFixture.state.hold = true;
      window.dispatchEvent(new Event("focus"));
    });
    await page.waitForFunction(() => window.capabilityFixture.state.calls === 1, null, {
      timeout: 3000,
    });
    await page.evaluate(() => {
      const f = window.capabilityFixture;
      f.setCapabilities({
        ...f.state.next,
        catalog_read: false,
        checked_at: "2026-12-21T12:01:00Z",
      });
      f.state.release();
    });
    await paints(page);
    assert.equal(await page.getByTestId("catalog").textContent(), "false");
  } finally {
    await page.close();
  }
});
