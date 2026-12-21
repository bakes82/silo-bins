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

test("control without session visibility suspends schedule actions", async () => {
  const page = await browser.newPage();
  try {
    await page.goto(
      `${baseURL}/tests/fixtures/permission-review.html?schedule=1`,
    );
    await page
      .getByText("No quick schedules set up yet.", { exact: false })
      .waitFor();
    assert.equal(
      await page
        .getByRole("button", {
          name: /^(Set Up Schedule|Advanced Rule|Run Check Now|New Time Rule)$/,
        })
        .count(),
      0,
    );
    await page
      .getByRole("status")
      .filter({ hasText: "Enforcement suspended" })
      .waitFor();
    assert.match(
      await page
        .getByRole("status")
        .filter({ hasText: "Enforcement suspended" })
        .innerText(),
      /admin:sessions:summary:read/,
    );
  } finally {
    await page.close();
  }
});

test("monitoring supplies visibility for schedule enforcement", async () => {
  const page = await browser.newPage();
  try {
    await page.goto(
      `${baseURL}/tests/fixtures/permission-review.html?schedule=1&visibility=1`,
    );
    await page
      .getByRole("button", { name: "Advanced Rule", exact: true })
      .waitFor();
    assert.equal(
      await page
        .getByRole("status")
        .filter({ hasText: "Enforcement suspended" })
        .count(),
      0,
    );
  } finally {
    await page.close();
  }
});

test("permission groups link dependencies without navigating away and separate approval from access", async () => {
  const page = await browser.newPage({viewport: {width: 390, height: 844}});
  try {
    await page.goto(`${baseURL}/tests/fixtures/permission-review.html?visibility=1`);
    await page.locator("#permission-admin-users").waitFor();
    assert.equal(await page.locator("li[id^=permission-]").count(), 12);
    const summary = page.locator("#permission-admin-sessions-summary-read");
    assert.match(await summary.innerText(), /Not explicitly approved/);
    assert.match(await summary.innerText(), /Effective access/);
    const before = page.url();
    await summary.getByRole("link", {name: "admin:monitor:read"}).first().click();
    assert.equal(page.url(), before);
    assert.equal(await page.evaluate(() => document.activeElement?.id), "permission-admin-monitor-read");
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  } finally { await page.close(); }
});

test("pending title cleanup directs restoration before retry and clears only after success", async () => {
  const page = await browser.newPage();
  try {
    await page.goto(`${baseURL}/tests/fixtures/permission-review.html?recovery=1`);
    const retry = page.getByRole("button", {name: "Retry cleanup", exact: true});
    await retry.waitFor();
    assert.equal(await retry.isDisabled(), true);
    await page.getByRole("status").filter({hasText: "Profile permission is missing"}).waitFor();
    await page.getByRole("button", {name: "Simulate restored profile grant"}).click();
    await page.waitForFunction(() => [...document.querySelectorAll('button')].some(button => button.textContent === 'Retry cleanup' && !button.disabled));
    await retry.click();
    await page.getByText("Title unlock cleanup", {exact: true}).waitFor({state: "detached"});
  } finally { await page.close(); }
});
