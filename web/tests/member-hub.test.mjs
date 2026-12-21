import assert from "node:assert/strict";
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

// Observe multiple paints after the error; a render/effect retry loop must stay
// stopped throughout this interval, not merely at its first error frame.
async function observePaints(page) {
  await page.evaluate(
    () =>
      new Promise((resolve) => {
        let remaining = 10;
        function frame() {
          if (--remaining === 0) resolve();
          else requestAnimationFrame(frame);
        }
        requestAnimationFrame(frame);
      }),
  );
}

test("failed Library load waits for an explicit Retry", async () => {
  const page = await browser.newPage();
  try {
    await page.goto(`${baseURL}/tests/fixtures/member-hub.html`);
    await page.getByRole("tab", { name: "Almanac & Crates" }).click();
    await page.getByRole("alert").filter({ hasText: "Library temporarily offline" }).waitFor();
    await observePaints(page);
    assert.equal(await page.evaluate(() => window.regression.libraryCalls), 1);
    await page.getByRole("button", { name: "Retry", exact: true }).click();
    await page.waitForFunction(() => window.regression.libraryCalls >= 2);
    await observePaints(page);
    assert.equal(await page.evaluate(() => window.regression.libraryCalls), 2);
  } finally {
    await page.close();
  }
});

test("profile switch never commits the previous profile's data", async () => {
  const page = await browser.newPage();
  try {
    await page.goto(`${baseURL}/tests/fixtures/member-hub.html`);
    await page.getByText("Emma", { exact: true }).first().waitFor();
    const firstCommit = await page.evaluate(() => window.switchProfile());
    assert.ok(
      !firstCommit.includes("Emma"),
      `Previous profile exposed in new profile's commit: ${firstCommit}`,
    );
    await page.getByText("Leo", { exact: true }).first().waitFor();
  } finally {
    await page.close();
  }
});

test("granting catalog access populates Fresh Harvest without reloading the page", async () => {
  const page = await browser.newPage();
  page.setDefaultTimeout(3000);
  try {
    await page.goto(`${baseURL}/tests/fixtures/member-hub.html`);
    await page.getByText("Emma", { exact: true }).first().waitFor();
    assert.equal(await page.getByText("Fresh Harvest", { exact: true }).count(), 0);
    await page.evaluate(() => window.enableCatalog());
    await page.getByText("Newly Granted Harvest", { exact: true }).first().waitFor();
    assert.equal(await page.evaluate(() => window.regression.statusCalls), 2);
  } finally {
    await page.close();
  }
});
