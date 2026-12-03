import {traceActivity,traceTimeline} from './channels_trace_time.mjs';
import {assertDataList} from './channels_controls.mjs';
import {writeFile} from 'node:fs/promises';
// The trace list and peek panel use the actual Web query and read model.
export async function traceList(page,context,browser,url,evidence,facts,part='all'){
 const stage=name=>writeFile(evidence+'/trace-stage.json',JSON.stringify({part,stage:name,at:Date.now()}));
 await stage('open-list');
 const modelPart=part==='model-io'||part==='model-config';
 const setViewport=async viewport=>{await page.setViewportSize(viewport);await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))))};
 const list=url+'/developer/observability';
 await setViewport({width:1400,height:980});
 if(part!=='detail'&&!modelPart){
 if(part!=='activity'&&part!=='visual'){
 await page.waitForFunction(()=>[...document.querySelectorAll('.obs-trace-list time[data-local-time]')].every(node=>/\d{2}:\d{2}:\d{2}/.test(node.textContent)&&/^\d{4}-\d{2}-\d{2} /.test(node.title)&&!/GMT|UTC|Asia\//.test(node.title)));
 const assertRows=async(expected)=>{await page.waitForFunction(count=>document.querySelectorAll('[data-execution-id]').length===count,expected)};
 await page.getByRole('searchbox',{name:'Search traces',exact:true}).fill(facts.main);
 await page.getByRole('searchbox',{name:'Search traces',exact:true}).press('Enter');
 await page.waitForURL(target=>target.searchParams.get('search')===facts.main);await assertRows(1);
 await page.getByRole('radio',{name:'Root Worker',exact:true}).check();
 await page.waitForURL(target=>target.searchParams.get('role')==='root');
 await page.getByRole('heading',{name:'No matching traces',exact:true}).waitFor();
 await page.getByRole('link',{name:'Clear all',exact:true}).first().click();
 await page.getByRole('button',{name:'All time',exact:true}).click();
 const panel=page.getByRole('dialog',{name:'All time',exact:true});await panel.waitFor();
 await page.getByLabel('Created before').fill('2000-01-01T00:00');
 await page.getByRole('button',{name:'Apply range',exact:true}).click();
 await page.getByRole('heading',{name:'No matching traces',exact:true}).waitFor();
 if(new Date(new URL(page.url()).searchParams.get('until')).toISOString()!=='1999-12-31T16:00:00.000Z')throw Error('local time filter submitted a different instant');
 await page.getByRole('link',{name:'Clear all',exact:true}).first().click();
 await page.getByRole('button',{name:'All time',exact:true}).click();
 await page.getByRole('link',{name:'Last 7 days',exact:true}).click();
 await page.waitForURL(target=>target.searchParams.has('since'));
 await page.getByRole('button',{name:'Custom range',exact:true}).click();
 await page.keyboard.press('Escape');
 await page.getByRole('button',{name:'Custom range',exact:true}).and(page.locator(':focus')).waitFor();
 await page.goto(list);
 const headers=await page.locator('.obs-trace-list thead th').allTextContents();
 if(headers.some(text=>/^(Name|Input)$/.test(text.trim()))||headers[0].trim()!=='Trace ID'||headers[3].trim()!=='Status'||headers[4].trim()!=='Trace')throw Error('trace identity/status columns regressed');
 if(await page.locator('th[aria-sort] svg').count()||await page.locator('.obs-cost small').count())throw Error('fixed sort or cost rows imply redundant actions/explanations');
 // Preserve existing column preferences while dropping the former Input column.
 await page.evaluate(()=>{localStorage.removeItem('steward.trace.columns.v5');localStorage.removeItem('steward.trace.columns.v4');localStorage.setItem('steward.trace.columns.v3',JSON.stringify([true,true,true,false,true,true,true,true,true,false,false]))});
 await page.reload();
 await page.getByRole('columnheader',{name:'Output',exact:true}).waitFor({state:'hidden'});
 await page.getByRole('columnheader',{name:'Status',exact:true}).waitFor({state:'hidden'});
 await page.getByRole('columnheader',{name:'Trace ID',exact:true}).waitFor({state:'hidden'});
 await page.evaluate(()=>{localStorage.removeItem('steward.trace.columns.v3');localStorage.setItem('steward.trace.columns.v4',JSON.stringify([true,true,true,true,true,false,true,true,true,true]))});await page.reload();
 await page.getByRole('columnheader',{name:'TTFT',exact:true}).waitFor({state:'hidden'});
 await page.getByRole('columnheader',{name:'Trace ID',exact:true}).waitFor({state:'visible'});
 await page.evaluate(()=>{localStorage.removeItem('steward.trace.columns.v4');localStorage.removeItem('steward.trace.columns.v5')});await page.reload();
 await page.getByRole('columnheader',{name:'Trace ID',exact:true}).waitFor({state:'visible'});
 await page.getByRole('button',{name:'Columns',exact:true}).click();
 await page.getByRole('checkbox',{name:'Show column: Output',exact:true}).uncheck();
 await page.keyboard.press('Escape');await page.reload();
 await page.getByRole('columnheader',{name:'Output',exact:true}).waitFor({state:'hidden'});
 await page.getByRole('button',{name:'Columns',exact:true}).click();
 await page.getByRole('checkbox',{name:'Show column: Output',exact:true}).check();
 await page.keyboard.press('Escape');
 }
 if(part==='list')return;
 if(part==='activity'){await traceActivity(page,context,browser,url,evidence);return;}
 const density=await page.locator('.obs-trace-list tbody tr').first().evaluate(row=>({height:row.getBoundingClientRect().height,font:parseFloat(getComputedStyle(row.querySelector('td')).fontSize)}));
 if(density.height>38||density.font!==12)throw Error('trace rows left the compact density: '+JSON.stringify(density));
 if(!await page.locator('.workspace-topbar').getByRole('button',{name:'All time',exact:true}).isVisible())throw Error('time range left the global header');
 await assertDataList(page);
 const createdWidth=await page.locator('.obs-col-created').evaluate(node=>node.getBoundingClientRect().width);
 if(createdWidth>120)throw Error('Created time column is no longer compact: '+createdWidth);
 const total=(await (await context.request.get(url+'/api/developer/traces')).json()).total;
 const activity=await page.locator('[data-trace-activity]').evaluate(node=>JSON.parse(node.dataset.traceActivity));
 if(activity.reduce((sum,bucket)=>sum+bucket.count,0)!==total)throw Error('activity histogram is not the complete filtered trace count');

 for(const theme of ['light','dark']){
  await page.evaluate(theme=>document.documentElement.classList.toggle('dark',theme==='dark'),theme);
  await page.screenshot({animations:'disabled',path:evidence+'/trace-list-'+theme+'.png',fullPage:true});
  await setViewport({width:1920,height:1080});
  await page.screenshot({animations:'disabled',path:evidence+'/trace-list-'+theme+'-wide.png',fullPage:true});
  await setViewport({width:1400,height:980});
  await page.getByRole('button',{name:'All time',exact:true}).click();
  await page.screenshot({animations:'disabled',path:evidence+'/trace-time-'+theme+'.png',fullPage:true});await page.keyboard.press('Escape');
 }
 await page.evaluate(()=>document.documentElement.classList.remove('dark'));
 await setViewport({width:390,height:844});
 if(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth))throw Error('trace list overflowed the mobile viewport');
 await page.waitForFunction(()=>document.querySelector('.obs-filter-rail')?.open===false);
 await assertDataList(page);
 await page.screenshot({animations:'disabled',path:evidence+'/trace-list-mobile.png',fullPage:true});
 await page.evaluate(()=>document.documentElement.classList.add('dark'));await page.screenshot({animations:'disabled',path:evidence+'/trace-list-mobile-dark.png',fullPage:true});await page.evaluate(()=>document.documentElement.classList.remove('dark'));
 if((await page.locator('.obs-trace-list .control-identifier-button').first().boundingBox()).height<44)throw Error('Trace ID copy control lost its mobile touch target');
 await page.getByRole('button',{name:'All time',exact:true}).click();
 const bounds=await page.getByRole('dialog',{name:'All time',exact:true}).boundingBox();
 if(!bounds||bounds.x<0||bounds.x+bounds.width>391)throw Error('date range popover clipped on mobile');
 await page.screenshot({animations:'disabled',path:evidence+'/trace-time-mobile.png',fullPage:true});await page.keyboard.press('Escape');
 await setViewport({width:1400,height:980});
 }
 if(part==='visual')return;
 await setViewport({width:1400,height:980});
 const traceRow=page.locator('[data-execution-id="'+facts.main+'"]'),trace=traceRow.locator('a.trace-open');
 await traceRow.locator('td').nth(1).click();
 const sheet=page.getByRole('dialog',{name:'Trace details',exact:true});await sheet.waitFor();await stage('detail-open');
 await page.getByRole('heading',{name:'Trace tree',exact:true}).waitFor();
 if(!modelPart){
 // Full identifiers are copied from dynamic detail fragments, including LAN
 // HTTP without Clipboard API. Do not write the developer's real clipboard.
 await page.evaluate(()=>{
  window.copyTestClipboard=Object.getOwnPropertyDescriptor(navigator,'clipboard');
  window.copyTestExec=document.execCommand;
  Object.defineProperty(navigator,'clipboard',{configurable:true,value:undefined});
  document.execCommand=command=>{if(command!=='copy')return false;window.copyTestValue=document.querySelector('.control-copy-buffer')?.value;return true};
 });
 await writeFile(evidence+'/trace-copy-controls.json',JSON.stringify(await page.locator('.obs-node-facts').evaluateAll(nodes=>nodes.map(node=>node.outerHTML)),null,2));
 const runCopy=page.locator('.obs-detail-pane .obs-node-facts button[data-copy-value]').last();
 await runCopy.waitFor();if(await runCopy.getAttribute('data-copy-value')!==facts.main)throw Error('copy control value differs from the Run ID: '+await runCopy.getAttribute('data-copy-value'));await runCopy.focus();await page.keyboard.press('Enter');
 await page.waitForFunction(id=>window.copyTestValue===id,facts.main);
 if(await page.locator('.control-copy-buffer').count()||!await runCopy.evaluate(node=>node===document.activeElement))throw Error('copy fallback leaked a buffer or moved focus');
 await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async()=>{throw Error('denied')}}}));
 await runCopy.click();await page.waitForFunction(id=>window.copyTestValue===id,facts.main);
 await page.evaluate(()=>{document.execCommand=()=>false});await runCopy.click();
 const manual=page.locator('.obs-detail-pane input[data-copy-fallback]');await manual.waitFor();
 if(await manual.inputValue()!==facts.main||!await manual.evaluate(node=>node.readOnly&&node.selectionStart===0&&node.selectionEnd===node.value.length))throw Error('manual copy lost the complete identifier');
 await page.evaluate(()=>{document.querySelectorAll('[data-copy-fallback]').forEach(node=>node.remove());document.execCommand=window.copyTestExec;if(window.copyTestClipboard)Object.defineProperty(navigator,'clipboard',window.copyTestClipboard);else delete navigator.clipboard;delete window.copyTestExec;delete window.copyTestClipboard;delete window.copyTestValue});
 const peek=await sheet.boundingBox();
 if(!peek||Math.abs(peek.width-700)>2||await sheet.evaluate(node=>node.matches(':modal')))throw Error('trace preview did not preserve the half-width non-modal layout');
 if((await page.locator('.obs-tree-pane').boundingBox()).height<500)throw Error('desktop trace tree was constrained to mobile height');
 const rootNode=page.locator('.obs-tree .run-node').first(),toggle=rootNode.locator('[data-observation-toggle]');
 const shell=await page.evaluate(()=>({sidebar:document.documentElement.classList.contains('sidebar-collapsed')}));
 const navigationCount=await page.evaluate(()=>performance.getEntriesByType('navigation').length);
 await page.locator('.obs-tree [data-observation-id="generation:'+facts.generation+'"] a').first().click();
 await page.getByRole('link',{name:'Frozen context, tools & sources',exact:true}).click();
 await page.locator('.context-item-link').nth(1).click();
 await page.locator('.context-content[data-context-index="1"]').waitFor();
 if(await sheet.count()!==1||await page.evaluate(()=>performance.getEntriesByType('navigation').length)!==navigationCount||await page.evaluate(()=>document.documentElement.classList.contains('sidebar-collapsed'))!==shell.sidebar)throw Error('Context item escaped its existing detail sheet or changed navigation');
 await page.getByRole('link',{name:'Complete stored item (JSON)',exact:true}).click();
 await page.waitForURL(target=>target.searchParams.get('format')==='json');
 if(await sheet.count()!==1)throw Error('Context format switch escaped the detail sheet');
 const rootTarget=new URL(await rootNode.locator('a.tree-heading').first().getAttribute('href'),url);
 await rootNode.locator('a.tree-heading').first().click();
 await page.waitForURL(rootTarget.href);
 if(await sheet.count()!==1)throw Error('Returning to trace root escaped the detail sheet');
 // Wait for the requested URL commit: old attributes can match while a full
 // navigation or sheet replacement is still pending. Then wait for the selected
 // root and its Input / Output view before mutating/resizing the newly installed tree.
 await rootNode.locator('a.tree-heading[aria-current="true"]').first().waitFor();
 await page.getByRole('link',{name:'Input / Output',exact:true}).and(page.locator('[aria-current=page]')).waitFor();
 await page.locator('.obs-tree-pane').waitFor();

 const nodeCount=await page.locator('.observation-node').count();await toggle.click();
 // The frozen tree program acknowledges the actual click asynchronously.
 await page.waitForFunction(button=>button?.isConnected&&button.getAttribute('aria-expanded')==='false',await toggle.elementHandle());
 if(await page.locator('.observation-node:visible').count()>=nodeCount||await toggle.getAttribute('aria-expanded')!=='false')throw Error('trace branch did not collapse');
 await toggle.click();
 await page.waitForFunction(button=>button?.isConnected&&button.getAttribute('aria-expanded')==='true',await toggle.elementHandle());
 const treeResize=page.getByRole('separator',{name:'Resize trace tree',exact:true});
 const widthBefore=(await page.locator('.obs-tree-pane').boundingBox()).width;
 await treeResize.focus();await treeResize.press('ArrowRight');
 if(Math.abs((await page.locator('.obs-tree-pane').boundingBox()).width-widthBefore-16)>2)throw Error('keyboard tree resizing failed');
 await treeResize.press('ArrowLeft');
 const handle=await treeResize.boundingBox();await page.mouse.move(handle.x+handle.width/2,handle.y+120);await page.mouse.down();await page.mouse.move(handle.x+handle.width/2+36,handle.y+120);await page.mouse.up();
 if((await page.locator('.obs-tree-pane').boundingBox()).width<widthBefore+32)throw Error('pointer tree resizing failed');
 const moved=await treeResize.boundingBox();await page.mouse.move(moved.x+moved.width/2,moved.y+120);await page.mouse.down();await page.mouse.move(moved.x+moved.width/2-36,moved.y+120);await page.mouse.up();
 const sheetResize=page.getByRole('separator',{name:'Resize details',exact:true}),outer=await sheetResize.boundingBox();
 await page.mouse.move(outer.x+outer.width/2,outer.y+100);await page.mouse.down();await page.mouse.move(outer.x+outer.width/2-64,outer.y+100);await page.mouse.up();
 if((await sheet.boundingBox()).width<760)throw Error('outer preview resizing failed');
 const movedOuter=await sheetResize.boundingBox();await page.mouse.move(movedOuter.x+movedOuter.width/2,movedOuter.y+100);await page.mouse.down();await page.mouse.move(movedOuter.x+movedOuter.width/2+64,movedOuter.y+100);await page.mouse.up();
 const rawInput=await page.locator('pre[data-json-source=input]').textContent();
 if(!await page.locator('.obs-io-input .control-json-tree').isVisible())throw Error('structured JSON preview missing');
 const branch=page.locator('.obs-io-input .control-json-branch').first();await branch.locator(':scope > summary').click();if(await branch.evaluate(node=>node.open))throw Error('JSON branch did not fold');await branch.locator(':scope > summary').click();
 await page.getByRole('button',{name:'JSON',exact:true}).click();
 if(!await page.locator('pre[data-json-source=input]').isVisible()||await page.locator('pre[data-json-source=input]').textContent()!==rawInput)throw Error('JSON toggle changed saved evidence');
 await page.getByRole('button',{name:'Formatted',exact:true}).click();
 const tones=await page.locator('.obs-type-icon').evaluateAll(nodes=>[...new Set(nodes.map(node=>getComputedStyle(node).color))]);if(tones.length<3)throw Error('trace types lost their semantic colors');
 await page.getByRole('searchbox',{name:'Search observations',exact:true}).fill('Model call');
 await page.waitForFunction(()=>[...document.querySelectorAll('.observation-node')].some(node=>node.hidden));
 if(await page.locator('.observation-node:visible').count()>=await page.locator('.observation-node').count()||!await page.locator('.obs-tree .run-node').first().isVisible())throw Error('node search lost filtering or ancestry');
 await page.getByRole('searchbox',{name:'Search observations',exact:true}).fill('');
 await page.waitForFunction(()=>[...document.querySelectorAll('.observation-node')].every(node=>!node.hidden));
 await page.getByRole('button',{name:'Expand details',exact:true}).click();
 if((await sheet.boundingBox()).width<1398)throw Error('trace preview did not expand');
 await page.getByRole('button',{name:'Expand details',exact:true}).click();
 const prior=page.getByRole('button',{name:'Previous trace',exact:true});
 if(await prior.isEnabled()){
  await prior.click();await page.waitForFunction(id=>document.querySelector('[data-trace-id]')?.dataset.traceId!==id,facts.main);
  await page.getByRole('button',{name:'Next trace',exact:true}).click();await page.waitForFunction(id=>document.querySelector('[data-trace-id]')?.dataset.traceId===id,facts.main);
 }
 }
 if(part==='detail')return;
 await page.locator('.obs-tree [data-observation-id="generation:'+facts.generation+'"] a').first().click();
 await page.locator('.obs-tree [data-observation-id="generation:'+facts.generation+'"] a[aria-current="true"]').first().waitFor();
 await page.locator('.obs-selected-name').filter({hasText:'Model call'}).waitFor();await stage('model-selected');
 await page.locator('.obs-generation-metrics').waitFor();
 const inputOutput=page.getByRole('link',{name:'Input / Output',exact:true});
 const activeInputOutput=inputOutput.and(page.locator('[aria-current=page]'));
 if(!await activeInputOutput.count())await inputOutput.click();
 await activeInputOutput.waitFor();
 await page.locator('.obs-io-input').waitFor();
 if(await page.locator('.obs-detail-tabs a').count()!==2)throw Error('observation repeated overlapping primary tabs');
 if(await sheet.getByText('Trace metrics',{exact:true}).count())throw Error('trace repeats a second metrics footer');
 await traceTimeline(page,evidence);
 if(await page.locator('.obs-tree .obs-node-name').filter({hasText:'Prepare context'}).count())throw Error('routine context preparation clutters the primary trace tree');
 for(const node of await page.locator('.observation-node[data-observation-kind=http]').all())if(!['failed','http_error'].includes(await node.locator('.obs-node-status').getAttribute('data-status')))throw Error('normal HTTP node clutters the primary trace tree');
 const normalCount=await page.locator('.observation-node').count();
 await page.getByRole('link',{name:/^Show internal observations/}).click();await page.waitForURL(target=>target.searchParams.get('internal')==='1');await page.getByRole('link',{name:'Hide internal observations',exact:true}).waitFor();
 if(await page.locator('.observation-node').count()<=normalCount||!await page.locator('.obs-tree .obs-node-name').filter({hasText:'Prepare context'}).count())throw Error('internal evidence was removed instead of hidden');
 await page.getByRole('link',{name:'Hide internal observations',exact:true}).click();await page.waitForURL(target=>target.searchParams.get('internal')!=='1');await page.getByRole('link',{name:/^Show internal observations/}).waitFor();
 for(const label of ['Input tokens','Output tokens','Cached input tokens','Cache write tokens','Output speed'])if(!await page.locator('.obs-generation-metrics dt').filter({hasText:label}).count())throw Error('missing model call metric '+label);
 for(const width of [1400,390,1920])for(const theme of ['light','dark']){
  if(width===1920&&theme==='dark')continue;
  await setViewport({width,height:980});await page.evaluate(value=>document.documentElement.classList.toggle('dark',value==='dark'),theme);
  for(const view of part==='model-io'?['io']:part==='model-config'?['details']:['io','details']){
   await stage('model-'+view+'-'+theme+'-'+width);
   await page.getByRole('link',{name:view==='io'?'Input / Output':'Details',exact:true}).click();
   if(view==='details'){
    await page.getByRole('heading',{name:'Model configuration',exact:true}).waitFor();
    if(await page.locator('.obs-io-section').count())throw Error('diagnostic view repeats message input/output');
   }else await page.locator('.obs-io-input .obs-message').first().waitFor();
   await page.locator('.obs-detail-pane').evaluate(node=>node.scrollTop=0);await sheet.locator('.control-sheet-body').evaluate(node=>node.scrollTop=0);
   await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
   if(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth)||await sheet.locator('.control-sheet-body').evaluate(node=>node.scrollWidth>node.clientWidth))throw Error('model details overflowed');
   await page.screenshot({animations:'disabled',path:`${evidence}/trace-model-${view}-${theme}-${width}.png`});
   if(width===390){await page.locator(view==='io'?'.obs-io-input':'.obs-generation-config').scrollIntoViewIfNeeded();await page.screenshot({animations:'disabled',path:`${evidence}/trace-model-${view}-${theme}-${width}-content.png`})}
  }
 }
 if(part==='model-io'){await stage('complete');return}
 await stage('drawer-captures');
 await setViewport({width:1400,height:980});await page.evaluate(()=>document.documentElement.classList.remove('dark'));
 await page.getByRole('link',{name:'Input / Output',exact:true}).click();
 await page.screenshot({animations:'disabled',path:evidence+'/trace-drawer-light.png',fullPage:true});
 await setViewport({width:1920,height:1080});
 await page.screenshot({animations:'disabled',path:evidence+'/trace-drawer-wide.png',fullPage:true});
 await setViewport({width:1400,height:980});
 await page.evaluate(()=>document.documentElement.classList.add('dark'));
 await page.screenshot({animations:'disabled',path:evidence+'/trace-drawer-dark.png',fullPage:true});
 await page.evaluate(()=>document.documentElement.classList.remove('dark'));
 await setViewport({width:390,height:844});
 if(await page.locator('.control-sheet').count()!==1||await page.locator('#observability-workbench').count()!==1)throw Error('trace drawer duplicated its content');
 await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
 await writeFile(evidence+'/trace-drawer-mobile.json',JSON.stringify(await page.evaluate(()=>({viewport:{width:innerWidth,height:innerHeight},headers:[...document.querySelectorAll('.control-sheet-header')].map(node=>({text:node.textContent,rect:node.getBoundingClientRect().toJSON()})),panes:[...document.querySelectorAll('.control-sheet-body,.obs-workbench,.obs-tree-pane,.obs-detail-pane')].map(node=>({className:node.className,rect:node.getBoundingClientRect().toJSON(),scrollHeight:node.scrollHeight}))})),null,2));
 await page.screenshot({animations:'disabled',path:evidence+'/trace-drawer-mobile.png'});
 await setViewport({width:1400,height:980});
 await page.locator('.obs-tree [data-observation-id="generation:'+facts.generation+'"] a').first().click();
 await page.waitForURL(target=>target.searchParams.has('obs'));
 await stage('close-and-restore-focus');
 await page.getByRole('button',{name:'Close details',exact:true}).click();
 await page.waitForURL(list);await sheet.waitFor({state:'detached'});
 await trace.and(page.locator(':focus')).waitFor();
 await stage('history-forward');
 await page.goForward();await sheet.waitFor();
 await page.keyboard.press('Escape');await page.waitForURL(list);await sheet.waitFor({state:'detached'});
 await trace.click();await sheet.waitFor();
 await page.getByRole('link',{name:'Open full page',exact:true}).click();
 await page.getByRole('heading',{name:'Trace tree',exact:true}).waitFor();
 if(await page.locator('.control-sheet').count())throw Error('full-page trace remained in a drawer');
 await page.goto(list);
 await stage('native-fallback');
 const plain=await browser.newContext({javaScriptEnabled:false});
 try{
  await plain.addCookies(await context.cookies());const fallback=await plain.newPage();await fallback.goto(list);
  await fallback.getByRole('searchbox',{name:'Search traces',exact:true}).fill(facts.main);
  await fallback.getByRole('searchbox',{name:'Search traces',exact:true}).press('Enter');
  await fallback.waitForURL(target=>target.searchParams.get('search')===facts.main);
  if(await fallback.locator('[data-execution-id]').count()!==1)throw Error('trace search requires JavaScript');
  await fallback.locator('.obs-activity-bucket[href]').first().click();await fallback.waitForURL(target=>target.searchParams.has('since')&&target.searchParams.has('until')&&target.searchParams.get('search')===facts.main);
  if(await fallback.locator('[data-execution-id]').count()!==1)throw Error('native histogram link lost the exact time bucket');
  await fallback.locator('a.trace-open').click();await fallback.getByRole('heading',{name:'Trace tree',exact:true}).waitFor();
 }finally{await plain.close()}
 await stage('complete');
}
