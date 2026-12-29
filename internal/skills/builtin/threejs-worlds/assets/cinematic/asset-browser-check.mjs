// Offline browser validation: node asset-browser-check.mjs OUTPUT_DIRECTORY.
import { createServer } from 'node:http';
import { readFile, mkdir, writeFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { dirname, resolve, extname, sep } from 'node:path';
import { fileURLToPath } from 'node:url';
const root=dirname(fileURLToPath(import.meta.url)), out=resolve(process.argv[2] || 'dist/asset-browser-check');
const require=createRequire(new URL('../../../../../../app/package.json',import.meta.url));
const { chromium }=require('playwright-core');
const types={'.html':'text/html','.mjs':'text/javascript','.js':'text/javascript','.json':'application/json','.glb':'model/gltf-binary'};
const server=createServer(async(req,res)=>{try {const path=resolve(root,'.'+decodeURIComponent(new URL(req.url,'http://localhost').pathname));if(!path.startsWith(root+sep)) throw Error('bad path');res.writeHead(200,{'Content-Type':types[extname(path)]||'application/octet-stream'});res.end(await readFile(path));}catch{res.writeHead(404);res.end();}});
await new Promise(done=>server.listen(0,'127.0.0.1',done));
await mkdir(out,{recursive:true});
const browser=await chromium.launch({executablePath:process.env.CHROME_PATH || 'C:/Program Files/Google/Chrome/Application/chrome.exe',headless:true,args:['--use-angle=swiftshader','--enable-unsafe-swiftshader']});
try {
  const page=await browser.newPage({viewport:{width:Number(process.env.ATLAS_CAPTURE_WIDTH || 1280),height:Number(process.env.ATLAS_CAPTURE_HEIGHT || 720)},deviceScaleFactor:1});page.setDefaultTimeout(120000);const errors=[];
  page.on('pageerror',error=>errors.push(error.message));page.on('console',msg=>{if(msg.type()==='error')errors.push(msg.text());});
  await page.route('**/*',route=>new URL(route.request().url()).hostname==='127.0.0.1'?route.continue():route.abort());
  await page.goto(`http://127.0.0.1:${server.address().port}/mill.html?wheel=asset`);
  try { await page.waitForFunction(()=>window.__millDebug?.wheelAsset && window.__cinematic,null,{timeout:20000}); }
  catch (error) { throw new Error(`Mill did not initialize: ${JSON.stringify(errors)}`, {cause:error}); }
  await page.evaluate(()=>window.__cinematic.renderAt(0));await page.screenshot({path:resolve(out,'mill.png')});
  const dressing=await page.evaluate(()=>({accepted:window.__millDebug.dressing.accepted.length,rejected:window.__millDebug.dressing.rejected,wear:!!window.__millDebug.dressing.group.getObjectByName('Worn ground at working positions')}));
  if(dressing.accepted!==3 || dressing.rejected.length || !dressing.wear) throw Error(`Dressing failed: ${JSON.stringify(dressing)}`);
  const nature=await page.evaluate(()=>{const r=window.__cinematic.renderer;r.info.autoReset=false;r.info.reset();window.__cinematic.renderAt(0);const out={forest:window.__millDebug.forest.stats,bank:window.__millDebug.bank.stats,grass:window.__millDebug.cover.stats.grass,triangles:r.info.render.triangles};r.info.autoReset=true;return out;});
  if(nature.bank.instances===0 || nature.forest.trees===0)throw Error(`Nature content failed: ${JSON.stringify(nature)}`);
  const qa = await page.evaluate(()=>window.__atlas3d.report());
  if (!qa.ok) throw Error(`QA failed: ${JSON.stringify(qa)}`);
  const levels=[];
  for(const distance of [8,20,45]) {
    const level=await page.evaluate(distance=>{const {scene,camera,renderer}=window.__cinematic,wheel=window.__millDebug.wheelAsset;scene.updateMatrixWorld(true);const position=wheel.getWorldPosition(camera.position.clone());camera.position.copy(position).add({x:0,y:0,z:distance});camera.lookAt(position);camera.updateMatrixWorld();renderer.render(scene,camera);return wheel.getCurrentLevel();},distance);
    levels.push(level);await page.screenshot({path:resolve(out,`wheel-${distance}m.png`)});
  }
  await page.goto(`http://127.0.0.1:${server.address().port}/asset-studio.html`);
  await page.waitForFunction(()=>window.__assetStudio,{timeout:120000});
  await page.screenshot({path:resolve(out,'studio-3quarter.png')});
  const studio=await page.evaluate(()=>({id:window.__assetStudio.manifest.asset_id, label:document.querySelector('#info').textContent, lod:document.querySelector('#lod').value}));
  if(studio.id!=='water-wheel' || studio.lod!=='0' || !studio.label.includes('3.69')) throw Error(JSON.stringify(studio));
  await page.selectOption('#lod','2');
  if(!await page.evaluate(()=>window.__assetStudio.model.levels[2].object.visible && !window.__assetStudio.model.levels[0].object.visible)) throw Error('Studio LOD selection failed');
  if(JSON.stringify(levels)!=='[0,1,2]' || errors.length) throw Error(JSON.stringify({levels,errors}));
  await writeFile(resolve(out,'report.json'),JSON.stringify({levels,errors,dressing,nature,qa,network:'localhost only'},null,2));
  console.log(JSON.stringify({out,levels,errors}));
} finally {await browser.close();await new Promise(done=>server.close(done));}

