import { fileURLToPath } from "node:url";
import { createServer } from "vite";
import { chromium } from "playwright";

const server = await createServer({ root: fileURLToPath(new URL("../", import.meta.url)), server: { host: "127.0.0.1", port: 0 } });
await server.listen();
const browser = await chromium.launch({ ...(process.env.CHROMIUM_EXECUTABLE_PATH ? { executablePath: process.env.CHROMIUM_EXECUTABLE_PATH } : {}) });
try {
  const page = await browser.newPage({ viewport: { width: 1440, height: 1050 }, deviceScaleFactor: 1 });
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  await page.goto(`http://127.0.0.1:${server.httpServer.address().port}/tests/fixtures/showcase.html#/bin/bin-1/overview`);
  await page.getByText("45 minutes of watch time left", { exact: true }).waitFor();
  await page.evaluate(() => document.fonts.ready);
  await page.screenshot({ path: fileURLToPath(new URL("../../docs/assets/dashboard.png", import.meta.url)) });
  await page.getByRole("button", { name: "Group Gate Pass", exact: true }).click();
  await page.getByRole("button", { name: /The Lantern Trail/ }).click();
  await page.getByRole("button", { name: "Select all", exact: true }).click();
  await page.getByRole("button", { name: "Enable temporary unlock" }).click();
  await page.getByText("A movie night for Emma and Leo, until 9:00 PM.").waitFor();
  await page.screenshot({ path: fileURLToPath(new URL("../../docs/assets/group-gate-pass.png", import.meta.url)) });
  await page.getByRole("dialog").screenshot({ path: fileURLToPath(new URL("../../docs/assets/group-gate-pass-detail.png", import.meta.url)) });
  if (errors.length) throw new Error(errors.join("\n"));
  console.log("Captured current dashboard and Group Gate Pass with fictional household data.");
} finally {
  await browser.close();
  await server.close();
}
