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
    ...(process.env.CHROMIUM_EXECUTABLE_PATH ? { executablePath: process.env.CHROMIUM_EXECUTABLE_PATH } : {}),
  });
});
after(async () => {
  await browser?.close();
  await server?.close();
});

test("hides scope-gated navigation tabs and buttons when optional scopes are missing", async () => {
  const page = await browser.newPage();
  try {
    await page.goto(`${baseURL}/tests/fixtures/scope-gating.html#/bin/bin-1/overview`);
    await page.getByRole("heading", { name: "Oakwood" }).waitFor();

    // Overview: Town Crier, Group Gate Pass, and Pause buttons must be hidden without sessions:control / catalog:read / profiles.
    assert.equal(await page.getByRole("button", { name: "Town Crier" }).count(), 0);
    assert.equal(await page.getByRole("button", { name: "Group Gate Pass" }).count(), 0);
    assert.equal(await page.getByRole("button", { name: /^Pause$/ }).count(), 0);

    // Members: Invites & Setup tab, Bays sub-tab, QR Guest Pass, Profiles & PIN, Add Shared Profile, Invite Bin Helper must be hidden.
    await page.goto(`${baseURL}/tests/fixtures/scope-gating.html#/bin/bin-1/members`);
    await page.getByRole("tab", { name: /People/ }).waitFor();
    assert.equal(await page.getByRole("tab", { name: /Invites & Setup/ }).count(), 0);
    assert.equal(await page.getByRole("tab", { name: /Bays/ }).count(), 0);
    assert.equal(await page.getByRole("button", { name: /QR Guest Pass/ }).count(), 0);
    assert.equal(await page.getByRole("button", { name: /Profiles & PIN/ }).count(), 0);
    assert.equal(await page.getByRole("button", { name: /Add Shared Profile/ }).count(), 0);
    assert.equal(await page.getByRole("button", { name: /Invite Bin Helper/ }).count(), 0);

    // Requests: Media Requests filter and Advanced: Auto-Rules tab must be hidden while Time & Title Asks remains visible.
    await page.goto(`${baseURL}/tests/fixtures/scope-gating.html#/bin/bin-1/requests`);
    await page.getByRole("tab", { name: /Time & Title Asks/ }).waitFor();
    assert.equal(await page.getByRole("tab", { name: /Media Requests/ }).count(), 0);
    assert.equal(await page.getByRole("tab", { name: /Advanced: Auto-Rules/ }).count(), 0);

    // Settings: Crates and Home Screen tabs must be hidden.
    await page.goto(`${baseURL}/tests/fixtures/scope-gating.html#/bin/bin-1/webhooks`);
    await page.getByRole("tab", { name: /Town Crier & Webhooks/ }).waitFor();
    assert.equal(await page.getByRole("tab", { name: /Crates/ }).count(), 0);
    assert.equal(await page.getByRole("tab", { name: /Home Screen/ }).count(), 0);
  } finally {
    await page.close();
  }
});

test("deep-linking to hidden routes renders calm ScopeUnavailableCard fallback", async () => {
  const page = await browser.newPage();
  try {
    const routes = [
      { hash: "#/bin/bin-1/collections", scope: "admin:users:collections", feature: "Crates is unavailable" },
      { hash: "#/bin/bin-1/home", scope: "admin:users:sections", feature: "Home Screen is unavailable" },
      { hash: "#/bin/bin-1/invites", scope: "admin:invitations", feature: "Invites & Setup is unavailable" },
    ];
    for (const r of routes) {
      await page.goto(`${baseURL}/tests/fixtures/scope-gating.html${r.hash}`);
      const card = page.getByRole("status").filter({ hasText: r.feature });
      await card.waitFor();
      const text = await card.textContent();
      assert.ok(text?.includes(r.scope), `Expected fallback card to mention ${r.scope}, got: ${text}`);
    }
  } finally {
    await page.close();
  }
});

test("Owner Setup hides Demand Radar when requests:moderate is missing and Re-check Scopes updates UI immediately", async () => {
  const page = await browser.newPage();
  try {
    await page.goto(`${baseURL}/tests/fixtures/scope-gating.html#/owner/bins`);
    await page.getByRole("tab", { name: /Service Health & Notices/ }).waitFor();

    // Demand & Capacity Radar tab hidden initially.
    assert.equal(await page.getByRole("tab", { name: /Demand & Capacity Radar/ }).count(), 0);

    // Open Service Health & Notices and verify Silo API Key Scopes checklist card + Re-check Scopes button.
    await page.getByRole("tab", { name: /Service Health & Notices/ }).click();
    await page.getByText("Silo API Key Scopes").waitFor();
    await page.getByRole("button", { name: "Re-check Scopes" }).click();

    // Demand & Capacity Radar tab appears immediately without full page reload!
    await page.getByRole("tab", { name: /Demand & Capacity Radar/ }).waitFor();
    assert.equal(await page.evaluate(() => window.scopeGatingState.refreshCalls), 1);
  } finally {
    await page.close();
  }
});
