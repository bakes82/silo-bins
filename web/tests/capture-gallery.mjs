import { fileURLToPath } from 'node:url';
import { mkdir, writeFile } from 'node:fs/promises';
import { createServer } from 'vite';
import { chromium } from 'playwright';

const output = fileURLToPath(new URL('../../docs/assets/screenshots/', import.meta.url));
await mkdir(output, { recursive: true });
const server = await createServer({ root: fileURLToPath(new URL('../', import.meta.url)), server: { host: '127.0.0.1', port: 0 } });
await server.listen();
const browser = await chromium.launch({ ...(process.env.CHROMIUM_EXECUTABLE_PATH ? { executablePath: process.env.CHROMIUM_EXECUTABLE_PATH } : {}) });
const base = `http://127.0.0.1:${server.httpServer.address().port}/tests/fixtures/showcase-gallery.html`;
const entries = [];
const failures = [];
const explore = process.argv.includes('--explore');
const only = process.env.GALLERY_ONLY;
const tab = name => page => page.getByRole('tab', { name: new RegExp(`^${name}`) }).click();
const button = name => page => page.getByRole('button', { name, exact: typeof name === 'string' }).first().click();
const fill = (id, value) => page => page.locator(`#${id}`).fill(value);
const select = (id, name) => async page => { await page.locator(`#${id}`).click(); await page.getByRole('option', { name }).first().click(); };
const plans = [
  ['owner-bins', 'Configured Bins', 'Owner', '/owner/bins'],
  ['owner-audit', 'Owner audit log', 'Owner', '/owner/audit'],
  ...['overview', 'requests', 'members', 'time-controls', 'passes', 'invites', 'collections', 'home', 'insights', 'webhooks'].map(route => [route, ({overview:'Household Home',requests:'Dispatch Queue',members:'Members', 'time-controls':'Gate Hours',passes:'Gate Passes',invites:'Invites & Setup',collections:'Crates',home:'Home Screen',insights:'Bin Ledger',webhooks:'Town Crier & Webhooks'})[route], 'Workspace', `/bin/bin-1/${route}`]),
  ['my-bin', 'My Bin', 'Member', '/my-bin'],
];
const owner = (id, title, steps) => plans.push([id, title, 'Owner', '/owner/bins', steps]);
const workspace = (id, title, route, steps) => plans.push([id, title, 'Workspace', `/bin/bin-1/${route}`, steps]);
const member = (id, title, steps) => plans.push([id, title, 'Member', '/my-bin', steps]);
owner('owner-radar', 'Demand & Capacity Radar', [tab('Demand & Capacity Radar')]);
owner('owner-templates', 'Bin templates', [tab('Templates')]);
owner('owner-health', 'Service Health & Notices', [tab('Service Health & Notices')]);
owner('owner-terminology', 'Terminology', [tab('Terminology')]);
owner('create-bin', 'Create a Bin', [button('Create Bin')]);
owner('create-template', 'Create a Bin template', [tab('Templates'), button(/Create Template|New Template/)]);
workspace('diagnostics', 'Flow Ceiling & Diagnostics', 'overview', [button(/Flow Ceiling & Diagnostics/)]);
workspace('town-crier', 'Town Crier message', 'overview', [button('Town Crier')]);
workspace('group-gate-pass', 'Group Gate Pass', 'overview', [button('Group Gate Pass'), button(/The Lantern Trail/), button('Select all'), button('Enable temporary unlock')]);
workspace('pause-profile', 'Pause a profile', 'overview', [button('Pause playback for Emma')]);
workspace('requests-asks', 'Time & Title Asks', 'requests', [tab('Time & Title Asks')]);
workspace('requests-media', 'Media Requests', 'requests', [tab('Media Requests')]);
workspace('request-rules', 'Automatic request rules', 'requests', [tab('Advanced: Auto-Rules')]);
workspace('create-request-rule', 'Create an automatic request rule', 'requests', [tab('Advanced: Auto-Rules'), button('Add Auto-Rule')]);
workspace('bays', 'Bays', 'members', [tab('Bays')]);
workspace('stewards', 'Bin Steward & Bin Helpers', 'members', [tab('Bin Steward & Bin Helpers')]);
workspace('devices', 'Household devices', 'members', [tab('Devices')]);
workspace('add-member', 'Add a member', 'members', [button('Add Member')]);
workspace('edit-member', 'Member settings', 'members', [button('Edit family')]);
workspace('profiles', 'Profiles & PIN', 'members', [button('Profiles & PIN')]);
workspace('login-sessions', 'Devices & Sign Out', 'members', [button('Devices and sessions for family')]);
workspace('guest-pass', 'QR Guest Pass', 'members', [button('QR Guest Pass')]);
workspace('create-bay', 'Create a Bay', 'members', [tab('Bays'), button('New Bay')]);
workspace('calendar', 'Gate Hours week calendar', 'time-controls', [tab('Week Calendar')]);
workspace('time-reserve', 'Time Reserve', 'time-controls', [tab('Time Reserve')]);
workspace('schedule', 'Set up a family schedule', 'time-controls', [button('Set Up Schedule')]);
workspace('advanced-rule', 'Advanced Gate Hours rule', 'time-controls', [button('Advanced Rule')]);
workspace('gate-exception', 'Open-Gate Exception', 'time-controls', [button('Open-Gate Exception')]);
workspace('watch-log', 'Watch Log', 'time-controls', [button('Watch Log')]);
workspace('adjust-time', 'Adjust watch time', 'time-controls', [button('Adjust / Note')]);
workspace('grant-pass', 'Grant a Gate Pass', 'passes', [button('Grant Gate Pass')]);
workspace('welcome', 'Welcome & Guidelines', 'invites', [tab('Welcome & Guidelines')]);
workspace('invite-qr', 'Share an invite QR code', 'invites', [button('Show QR code for EXAMPLE-ONLY')]);
workspace('share-crate', 'Share a Crate', 'collections', [button('Share a Crate')]);
workspace('home-override', 'Scoped Home layout', 'home', [button('Add Override')]);
workspace('scheduled-layout', 'Scheduled Home layout', 'home', [button('New Scheduled Layout')]);
for (const [id, label] of [['viewing','Viewing Overview'],['activity','Full Activity'],['killed-streams','Killed Streams'],['bandwidth','Health & Bandwidth'],['rewind','Rewind & Records']]) workspace(id, label, 'insights', [tab(label)]);
workspace('webhook-destination', 'Add a webhook destination', 'webhooks', [button('Add Destination')]);
member('my-requests', 'My Requests', [tab('My Requests')]);
member('my-devices', 'My Devices', [tab('My Devices')]);
member('my-library', 'My Almanac & Crates', [tab('Almanac & Crates')]);
member('ask-time', 'Ask for more time', [button('Ask for more time')]);
member('ask-pass', 'Ask for a Gate Pass', [button('Ask for Gate Pass')]);
member('ask-reward', 'Request a reward', [button('Request Reward')]);
member('playback-help', 'Playback help', [button("Something isn't working?")]);


owner('edit-bin', 'Bin settings: Basics & Group', [button('Edit Oakwood')]);
owner('bin-capacity', 'Bin settings: Capacity & Team', [button('Edit Oakwood'), button('Continue')]);
owner('bin-capabilities', 'Bin settings: Capabilities & Review', [button('Edit Oakwood'), button('Continue'), button('Continue')]);
owner('maintenance', 'Schedule a maintenance notice', [tab('Service Health & Notices'), button('Schedule Maintenance Notice')]);
workspace('device-name', 'Rename a household device', 'members', [tab('Devices'), button('Rename')]);
workspace('profile-pin', 'Set a profile PIN', 'members', [button('Profiles & PIN'), button('Set PIN')]);
workspace('bank-reward', 'Reward Time Reserve', 'time-controls', [tab('Time Reserve'), button('Reward / Adjust Time Reserve')]);
for (const [i, title] of ['Devices', 'Schedule & Limits', 'Warnings & Review'].entries()) {
  workspace(`rule-step-${i+2}`, `Gate Hours rule: ${title}`, 'time-controls', [button('Advanced Rule'), button(/Weeknight Curfew/), ...Array.from({length:i+1}, () => button('Continue'))]);
}
for (const [i, title] of ['Format & Quality', 'Content, People & Studios', 'Review & Save'].entries()) {
  workspace(`request-rule-step-${i+2}`, `Automatic request rule: ${title}`, 'requests', [tab('Advanced: Auto-Rules'), button('Add Auto-Rule'), button('G/PG All-Ages'), ...Array.from({length:i+1}, () => button('Continue'))]);
}
const webhookSteps = [button('Add Destination'), button(/Generic HMAC/), fill('wh-dest-name', 'Household updates'), fill('wh-dest-url', 'https://example.com/silo-events'), button('Continue')];
workspace('webhook-alerts', 'Webhook alerts to route', 'webhooks', webhookSteps);
workspace('webhook-digest', 'Weekly digest settings', 'webhooks', [...webhookSteps, button('Continue')]);
const passSteps = [button('Grant Gate Pass'), button(/Allow downloads for a trip/), select('tp-member', /family/), button('Continue')];
workspace('pass-unlocks', 'Gate Pass permissions', 'passes', passSteps);
workspace('pass-review', 'Gate Pass duration & review', 'passes', [...passSteps, button('Continue')]);
workspace('crate-preview', 'Crate audience preview', 'collections', [button('Share a Crate'), select('shelf-source-col', /Weekend Adventures/), button('Preview Per-Person Crate')]);

async function settle(page) {
  await page.evaluate(() => document.fonts.ready);
  await page.waitForTimeout(550);
}

try {
  for (const [id, title, category, route, steps = []] of plans) {
    if (only && !id.match(new RegExp(only))) continue;
    const page = await browser.newPage({ viewport: { width: 1440, height: 1100 }, deviceScaleFactor: 1, reducedMotion: 'reduce' });
    page.setDefaultTimeout(6000);
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    await page.route('**/api/**', request => { errors.push(`Unmocked API: ${request.request().method()} ${request.request().url()}`); return request.fulfill({ status: 500, json: { error: 'Screenshot fixture has no response for this endpoint.' } }); });
    try {
      await page.goto(`${base}${category === 'Member' ? '?member' : ''}#${route}`);
      await page.locator('main').waitFor();
      await settle(page);
      for (const step of steps) { await step(page); await settle(page); }
      if (explore) console.log(JSON.stringify({ id, buttons: await page.getByRole('button').allTextContents(), tabs: await page.getByRole('tab').allTextContents(), fields: await page.locator('input, [role=combobox]').evaluateAll(els => els.map(el=>({id:el.id,label:el.getAttribute('aria-label'),placeholder:el.getAttribute('placeholder'),value:el.value}))), errors }));
      else {
        if (errors.length) throw new Error(errors.join('; '));
        const dialog = await page.getByRole('dialog').isVisible().catch(() => false);
        await page.screenshot({ path: `${output}${id}.png`, fullPage: !dialog, animations: 'disabled' });
        entries.push({ id, title, category, src: `assets/screenshots/${id}.png` });
        console.log(`Captured ${id}`);
      }
    } catch (error) { failures.push(`${id}: ${error.message}; ${errors.join('; ')}`); }
    finally { await page.close(); }
  }
  if (failures.length) throw new Error(failures.join('\n'));
  if (!explore && !only) await writeFile(fileURLToPath(new URL('../../docs/gallery.json', import.meta.url)), JSON.stringify(entries, null, 2) + '\n');
} finally { await browser.close(); await server.close(); }
