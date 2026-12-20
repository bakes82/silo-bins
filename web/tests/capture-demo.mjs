// Capture the running, seeded Silo installation. No API mocks or UI replacements.
import assert from 'node:assert/strict';
import { mkdir, readFile, writeFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { chromium } from 'playwright';

const origin = process.env.DEMO_ORIGIN || 'http://localhost:8090';
const installation = process.env.DEMO_INSTALLATION || '6';
const base = `${origin}/api/v2/plugin-content/plugins/${installation}`;
const video = process.env.DEMO_VIDEO === '1';
const output = fileURLToPath(new URL(video ? '../../dist/showcase-film/full/' : '../../docs/assets/screenshots/', import.meta.url));
const sections = fileURLToPath(new URL(video ? '../../dist/showcase-film/ui/' : '../../docs/assets/sections/', import.meta.url));
const manifest = fileURLToPath(new URL('../../docs/gallery.json', import.meta.url));
await Promise.all([mkdir(output, {recursive:true}), mkdir(sections, {recursive:true})]);
const browser = await chromium.launch({executablePath:process.env.CHROMIUM_EXECUTABLE_PATH});
async function session(username, password) {
  assert.ok(username && password, 'Set DEMO_USER/PASSWORD and DEMO_MEMBER_USER/PASSWORD for the local seeded environment.');
  const context = await browser.newContext({viewport:{width:1440,height:video?720:1000},deviceScaleFactor:1,reducedMotion:'reduce'});
  const response = await context.request.post(`${origin}/api/v2/auth/login`,{data:{username,password}});
  assert.equal(response.status(),200,'Demo login failed');
  const auth = await response.json();
  const headers = {Authorization:`Bearer ${auth.access_token}`};
  const profiles = await (await context.request.get(`${origin}/api/v2/profiles`,{headers})).json();
  headers['X-Profile-ID'] = profiles.items.find(p=>p.is_primary)?.id || profiles.items[0].id;
  const launch = await context.request.post(`${origin}/api/v2/auth/plugin-launch`,{headers,data:{installation_id:Number(installation)}});
  assert.equal(launch.status(),200,'Demo plugin launch failed');
  return context;
}
const admin = await session(process.env.DEMO_USER,process.env.DEMO_PASSWORD);
const memberContext = await session(process.env.DEMO_MEMBER_USER,process.env.DEMO_MEMBER_PASSWORD);
const boot = await (await admin.request.get(`${base}/api/bootstrap`)).json();
const bin = boot.managed_bins.find(bin=>bin.name==='Extended Family Bin') || boot.managed_bins[0];
const binId=bin.id, binName=bin.name;
const only=process.env.GALLERY_ONLY;
const explore=process.argv.includes('--explore');
const entries=[],failures=[];
const tab = name => page => page.getByRole('tab', { name: new RegExp(`^${name}`) }).click();
const button = name => page => page.getByRole('button', { name, exact: typeof name === 'string' }).first().click();
const fill = (id, value) => page => page.locator(`#${id}`).fill(value);
const select = (id, name) => async page => { await page.locator(`#${id}`).click(); await page.getByRole('option', { name }).first().click(); };
const plans = [
  ['owner-bins', 'Configured Bins', 'Owner', '/owner/bins'],
  ['owner-audit', 'Owner audit log', 'Owner', '/owner/audit'],
  ...['overview', 'requests', 'members', 'time-controls', 'passes', 'invites', 'collections', 'home', 'insights', 'webhooks'].map(route => [route, ({overview:'Household Home',requests:'Dispatch Queue',members:'Members', 'time-controls':'Gate Hours',passes:'Gate Passes',invites:'Invites & Setup',collections:'Crates',home:'Home Screen',insights:'Bin Ledger',webhooks:'Town Crier & Webhooks'})[route], 'Workspace', `/bin/${binId}/${route}`]),
  ['my-bin', 'My Bin', 'Member', '/my-bin'],
];
const owner = (id, title, steps) => plans.push([id, title, 'Owner', '/owner/bins', steps]);
const workspace = (id, title, route, steps) => plans.push([id, title, 'Workspace', `/bin/${binId}/${route}`, steps]);
const member = (id, title, steps) => plans.push([id, title, 'Member', '/my-bin', steps]);
owner('owner-radar', 'Demand & Capacity Radar', [tab('Demand & Capacity Radar')]);
owner('owner-templates', 'Bin templates', [tab('Templates')]);
owner('owner-health', 'Service Health & Notices', [tab('Service Health & Notices')]);
owner('owner-terminology', 'Terminology', [tab('Terminology')]);
owner('create-bin', 'Create a Bin', [button('Create Bin')]);
owner('create-template', 'Create a Bin template', [tab('Templates'), button(/Create Template|New Template/)]);
workspace('diagnostics', 'Flow Ceiling & Diagnostics', 'overview', [button(/Flow Ceiling & Diagnostics/)]);
workspace('town-crier', 'Town Crier message', 'overview', [button('Town Crier')]);
workspace('group-gate-pass', 'Group Gate Pass', 'overview', [button('Group Gate Pass'), async page => { await page.getByPlaceholder('Search Bin catalog...').fill('Jurassic'); await page.getByRole('button', {name: /Jurassic Park/}).first().click(); }, async page => { await page.getByRole('checkbox', {name:/Lucas.*lucas/}).check(); await page.getByRole('checkbox', {name:/Mia.*mia/}).check(); }, async page => { const toggle = page.getByRole('button', {name:'Enable temporary unlock'}); if (await toggle.count()) await toggle.click(); }]);
workspace('pause-profile', 'Pause a profile', 'overview', [button('Pause playback for Emma')]);
workspace('requests-asks', 'Time & Title Asks', 'requests', [tab('Time & Title Asks')]);
workspace('requests-media', 'Media Requests', 'requests', [tab('Media Requests')]);
workspace('request-rules', 'Automatic request rules', 'requests', [tab('Advanced: Auto-Rules')]);
workspace('create-request-rule', 'Create an automatic request rule', 'requests', [tab('Advanced: Auto-Rules'), button('Add Auto-Rule')]);
workspace('bays', 'Bays', 'members', [tab('Bays')]);
workspace('stewards', 'Bin Steward & Bin Helpers', 'members', [tab('Bin Steward & Bin Helpers')]);
workspace('devices', 'Household devices', 'members', [tab('Devices')]);
workspace('add-member', 'Add a member', 'members', [button('Add Member')]);
workspace('edit-member', 'Member settings', 'members', [button('Edit emma')]);
workspace('profiles', 'Profiles & PIN', 'members', [button('Profiles & PIN')]);
workspace('login-sessions', 'Devices & Sign Out', 'members', [button('Devices and sessions for emma')]);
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
workspace('invite-qr', 'Share an invite QR code', 'invites', [button(/Show QR code for/)]);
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


owner('edit-bin', 'Bin settings: Basics & Group', [button(`Edit ${binName}`)]);
owner('bin-capacity', 'Bin settings: Capacity & Team', [button(`Edit ${binName}`), button('Continue')]);
owner('bin-capabilities', 'Bin settings: Capabilities & Review', [button(`Edit ${binName}`), button('Continue'), button('Continue')]);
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
const passSteps = [button('Grant Gate Pass'), button(/Allow downloads for a trip/), select('tp-member', /emma/), button('Continue')];
workspace('pass-unlocks', 'Gate Pass permissions', 'passes', passSteps);
workspace('pass-review', 'Gate Pass duration & review', 'passes', [...passSteps, button('Continue')]);
workspace('crate-preview', 'Crate audience preview', 'collections', [button('Share a Crate'), select('shelf-source-col', /Kids & Family Favorites/), button('Preview Per-Person Crate')]);



async function settle(page) {
  await page.waitForLoadState('networkidle', {timeout:8000}).catch(()=>{});
  await page.evaluate(async()=>{await document.fonts.ready; await Promise.all([...document.images].map(img=>img.decode().catch(()=>{})));});
  await page.waitForTimeout(250);
}

async function capture(page,id,title,category) {
  const dialog=page.getByRole('dialog').last();
  const inDialog=await dialog.isVisible().catch(()=>false);
  const parts=[];
  // Record each readable viewport first, including lower portions of scrollable dialogs.
  const scrollMetrics=await page.evaluate(inDialog=>{
    const root=inDialog?[...document.querySelectorAll('[role=dialog]')].at(-1):document.documentElement;
    const scrollable=[root,...root.querySelectorAll('*')].filter(el=>el.scrollHeight>el.clientHeight+40&&['auto','scroll'].includes(getComputedStyle(el).overflowY));
    const target=inDialog?scrollable.sort((a,b)=>(b.scrollHeight-b.clientHeight)-(a.scrollHeight-a.clientHeight))[0]:document.scrollingElement;
    if(target) target.setAttribute('data-capture-scroll','true');
    return {height:target?.scrollHeight||1000,viewport:target?.clientHeight||1000};
  },inDialog);
  const max=Math.max(0,scrollMetrics.height-scrollMetrics.viewport);
  const offsets=[0];
  for(let offset=scrollMetrics.viewport*0.85;offset<max;offset+=scrollMetrics.viewport*0.85) offsets.push(Math.round(offset));
  if(max>40) offsets.push(max);
  for(const [index,offset] of offsets.entries()) {
    await page.evaluate(y=>{const el=document.querySelector('[data-capture-scroll]');if(el)el.scrollTop=y;},offset);
    await page.waitForTimeout(100);
    const src=`assets/sections/${id}-${index+1}.png`;
    await page.screenshot({path:`${sections}${id}-${index+1}.png`,animations:'disabled'});
    parts.push({src,label: offsets.length>1?`${title} — section ${index+1} of ${offsets.length}`:title,offset});
  }
  await page.evaluate(()=>{document.querySelectorAll('[data-capture-scroll]').forEach(el=>{el.scrollTop=0;el.removeAttribute('data-capture-scroll');});scrollTo(0,0);});
  if(inDialog) {
    // Expand the dialog only for its separate complete image, retaining authentic controls.
    await dialog.evaluate(root=>{
      root.style.cssText+=';position:relative;top:0;left:0;transform:none;max-height:none;height:auto;margin:20px auto;overflow:visible';
      for(const el of root.querySelectorAll('*')) if(el.scrollHeight>el.clientHeight+20&&['auto','scroll'].includes(getComputedStyle(el).overflowY)) el.style.cssText+=';max-height:none;height:auto;overflow:visible';
    });
    await dialog.screenshot({path:`${output}${id}.png`,animations:'disabled'});
  } else await page.screenshot({path:`${output}${id}.png`,fullPage:true,animations:'disabled'});
  entries.push({id,title,category,src:`assets/screenshots/${id}.png`,source:'seeded-demo',sections:parts});
  console.log(`Captured ${id}: complete image + ${parts.length} readable section(s)`);
}

try {
  for(const [id,title,category,route,steps=[]] of plans) {
    if(only&&!new RegExp(only).test(id))continue;
    const page=await (category==='Member'?memberContext:admin).newPage();
    page.setDefaultTimeout(6500);
    const errors=[];
    page.on('pageerror',error=>errors.push(error.message));
    page.on('response',response=>{if(response.url().startsWith(`${base}/api/`)&&response.status()>=400)errors.push(`${response.status()} ${new URL(response.url()).pathname}`);});
    try {
      await page.goto(`${base}/#${route}`);
      await page.locator('main').waitFor();
      await settle(page);
      for(const step of steps){await step(page);await settle(page);}
      if(explore) console.log(JSON.stringify({id,buttons:await page.getByRole('button').allTextContents(),tabs:await page.getByRole('tab').allTextContents(),errors}));
      else {assert.deepEqual(errors,[],id);await capture(page,id,title,category);}
    } catch(error){failures.push(`${id}: ${error.message}; ${errors.join('; ')}`);}
    finally{await page.close();}
  }
  if(!explore&&!video){
    const prior=only?JSON.parse(await readFile(manifest,'utf8')):[];
    const captured=new Map(entries.map(entry=>[entry.id,entry]));
    const merged=only?prior.map(entry=>captured.get(entry.id)||entry):entries;
    for(const entry of entries) if(!merged.some(item=>item.id===entry.id))merged.push(entry);
    // Keep successful captures reviewable if an unrelated screen needs another pass.
    await writeFile(manifest,JSON.stringify(merged,null,2)+'\n');
  }
  if(failures.length)throw new Error(failures.join('\n'));
}finally{await browser.close();}
