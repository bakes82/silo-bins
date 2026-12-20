import assert from 'node:assert/strict';
import { readFile, writeFile, mkdir, readdir } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { createServer } from 'vite';
import { chromium } from 'playwright';
const root=fileURLToPath(new URL('../../',import.meta.url));
const output=`${root}dist/showcase-film/`;
await mkdir(output,{recursive:true});
const scenes=JSON.parse(await readFile(`${root}scripts/showcase/storyboard.json`,'utf8'));
const files=await readdir(`${output}ui`);
let cursor=0;
const stamp=t=>`${String(Math.floor(t/3600)).padStart(2,'0')}:${String(Math.floor(t/60)%60).padStart(2,'0')}:${String(t%60).padStart(2,'0')}.000`;
let captions='WEBVTT\n\n',chapters='WEBVTT\n\n';
for(const scene of scenes){
  if(scene.id){
    const available=files.filter(name=>name.startsWith(`${scene.id}-`)&&/\d+\.png$/.test(name)).sort((a,b)=>a.localeCompare(b,undefined,{numeric:true}));
    assert.ok(available.length,`No live captures for ${scene.id}`);
    const index=scene.part==='last'?available.length-1:Number(scene.part)-1;
    assert.ok(available[index],`Missing part ${scene.part} for ${scene.id}`);
    scene.src=`dist/showcase-film/ui/${available[index]}`;
  }
  scene.start=cursor;cursor+=scene.duration;scene.end=cursor;
  captions+=`${stamp(scene.start)} --> ${stamp(scene.end)}\n${scene.caption}\n\n`;
  chapters+=`${stamp(scene.start)} --> ${stamp(scene.end)}\n${scene.title.replaceAll('\n',' ')}\n\n`;
}
await writeFile(`${output}scenes.json`,JSON.stringify(scenes,null,2)+'\n');
await writeFile(`${root}docs/assets/showcase.vtt`,captions.trimEnd()+'\n');
await writeFile(`${root}docs/assets/tour-chapters.vtt`,chapters.trimEnd()+'\n');
await writeFile(`${root}docs/tour.json`,JSON.stringify({duration:cursor,resolution:[1920,1080],music:'Original instrumental background music; no sound effects or voiceover',scenes:scenes.map(({src,...scene})=>scene)},null,2)+'\n');
const server=await createServer({root,configFile:false,optimizeDeps:{noDiscovery:true,entries:[]},cacheDir:`${root}web/node_modules/.vite-showcase`,server:{host:'127.0.0.1',port:0}});
await server.listen();
const browser=await chromium.launch({executablePath:process.env.CHROMIUM_EXECUTABLE_PATH});
try{
  const page=await browser.newPage({viewport:{width:1920,height:1080},deviceScaleFactor:1,reducedMotion:'reduce'});
  for(let i=0;i<scenes.length;i++){
    await page.goto(`http://127.0.0.1:${server.httpServer.address().port}/scripts/showcase/promo.html?scene=${i}`);
    await page.waitForFunction(()=>window.frameReady);
    await page.evaluate(async()=>{await document.fonts.ready;await Promise.all([...document.images].filter(img=>img.getAttribute('src')).map(img=>img.decode()));});
    await page.screenshot({path:`${output}scene-${i}.png`});
    if(i===0)await page.screenshot({path:`${root}docs/assets/promo-poster.png`});
  }
  console.log(`Rendered ${scenes.length} stationary frames, ${cursor} seconds total, 1920×1080.`);
}finally{await browser.close();await server.close();}
