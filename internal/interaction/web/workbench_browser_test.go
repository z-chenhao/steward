package web

import (
	"context"
	"io"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/z-chenhao/assistant/internal/artifact"
	"github.com/z-chenhao/assistant/internal/conversation"
	"github.com/z-chenhao/assistant/internal/plugin/webworkbench/contract"
	"github.com/z-chenhao/assistant/internal/task"
)

func TestWorkbenchBrowserOriginalStylesAndPinnedUpdates(t *testing.T) {
	if os.Getenv("STEWARD_TEST_APP_BROWSER") != "1" {
		t.Skip("run by browser gate")
	}
	original := originalWorkbenchPresentation(t)
	ref := "sha256:" + strings.Repeat("a", 64)
	legacy := languageServer()
	legacy.Tasks = workspaceReader{}
	legacy.Memory = &ownerMemoryReader{}
	managed := languageServer()
	managed.Tasks = workspaceReader{}
	managed.Memory = &ownerMemoryReader{}
	managed.WebWorkbench = func(_ context.Context, reference string) (contract.Presentation, string, bool, error) {
		if reference != "" && reference != ref {
			return contract.Presentation{}, "", true, errWorkbenchUnavailable
		}
		return original, ref, true, nil
	}
	a, b := httptest.NewServer(legacy), httptest.NewServer(managed)
	defer a.Close()
	defer b.Close()
	evidence := os.Getenv("STEWARD_APP_BROWSER_EVIDENCE")
	if evidence == "" {
		evidence = t.TempDir()
	}
	evidence = filepath.Join(evidence, "web-workbench")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	script := `import {chromium} from '../../../guest-browser/node_modules/playwright-core/index.mjs';
import {mkdir,writeFile} from 'node:fs/promises';
import {assertDataList} from '../../../tests/system/channels_controls.mjs';
const [legacy,managed,evidence,revision]=process.argv.slice(1);await mkdir(evidence,{recursive:true});
const browser=await chromium.launch({headless:true,...(process.env.STEWARD_BROWSER_EXECUTABLE?{executablePath:process.env.STEWARD_BROWSER_EXECUTABLE}:{})});
const results=[];
try{
 for(const mobile of [false,true])for(const theme of ['light','dark']){
  const context=await browser.newContext({extraHTTPHeaders:{Authorization:"Bearer private-token-at-least-24-bytes"},viewport:mobile?{width:390,height:844}:{width:1440,height:1000},colorScheme:theme});
  const page=await context.newPage(),errors=[];page.on('pageerror',error=>errors.push(error.message));
  for(const path of ['/tasks','/tasks/task:visible','/tasks/executions/owned-root','/']){
   const samples=[];
   for(const [index,url] of [legacy,managed].entries()){
    await page.goto(url+path);await page.evaluate(()=>document.fonts.ready);
    const main=page.locator('main');await main.waitFor();
    if(await page.locator('.task-table').count()===0&&path==='/tasks')throw Error('nonempty table unavailable '+url+' '+await page.locator('h1').textContent());
    const sample=await main.evaluate(main=>{
     const properties=['display','position','fontFamily','fontSize','lineHeight','fontWeight','color','backgroundColor','paddingTop','paddingRight','paddingBottom','paddingLeft','marginTop','marginBottom','borderTopWidth','borderRadius','gridTemplateColumns','gap'];
     return [...main.querySelectorAll('h1,h2,.task-rule-name,.task-table th,.task-table td,.task-objective,.task-rule-facts,.execution-heading,.execution-summary,.execution-main,.welcome,.welcome p,.composer,.composer textarea')].map(node=>{
      const style=getComputedStyle(node);return {tag:node.tagName,cls:node.className,styles:Object.fromEntries(properties.map(key=>[key,style[key]]))};
     });
    });
    if(sample.length===0)throw Error('empty computed style evidence '+path);
    samples.push(sample);
    if(index===1){
     const config=await page.locator('#web-workbench-config').textContent();if(JSON.parse(config).revision!==revision)throw Error('managed config lost graph');
     const sheet=page.locator('link[href*="/api/workbench/style?"]');if(await sheet.count()!==1)throw Error('managed stylesheet missing');
     const css=await context.request.get(new URL(await sheet.getAttribute('href'),managed).href);if(!css.ok()||css.headers()['x-steward-workbench-reader']!==revision)throw Error('stylesheet lost graph');
     await page.screenshot({path:evidence+'/'+theme+'-'+(mobile?'mobile':'desktop')+'-'+(path==='/'?'chat':path.includes('executions')?'execution':path==='/tasks'?'list':'task')+'.png',fullPage:true});
    }
   }
   if(JSON.stringify(samples[0])!==JSON.stringify(samples[1]))throw Error('computed styles differ '+theme+' '+mobile+' '+path+'\n'+JSON.stringify(samples.map(sample=>sample.filter((row,i)=>JSON.stringify(row)!==JSON.stringify(samples[0][i])))));
  }

  // Retained native Memory has an old 12px toolbar override. Current shared
  // controls must preserve search/filter alignment without rewriting its CSS.
  await page.goto(managed+'/developer/memory');
  await page.getByRole('button',{name:'Filters',exact:true}).waitFor();
  if(await page.locator('tr[data-memory-ref]').count()!==1)throw Error('empty compatibility list fixture');
  await page.setViewportSize({width:320,height:844});await assertDataList(page);
  if(!await page.locator('link[href="/style-base.css"]').count())throw Error('current Memory still uses frozen shared controls');
  await page.screenshot({path:evidence+'/'+theme+'-'+(mobile?'mobile':'desktop')+'-memory-compat-320.png',fullPage:true});
  await page.goto(managed+'/tasks');
  const update=page.waitForResponse(response=>response.url().includes('/api/updates?'));
  const response=await update;
  if(!response.ok()||response.request().headers()['x-steward-workbench-reader']!==revision||response.headers()['x-steward-workbench-reader']!==revision)throw Error('live update lost original reader');
  await page.locator('[data-execution-open]').first().click();
  await page.locator('.control-sheet #execution-detail').waitFor();
  if(!page.url().includes('/tasks/executions/owned-root'))throw Error('sheet history missing');
  await page.goBack();await page.locator('.control-sheet #execution-detail').waitFor({state:'hidden'});
  await page.goForward();await page.locator('.control-sheet #execution-detail').waitFor();
  if(errors.length)throw Error(errors.join('\n'));
  results.push({mobile,theme,nonempty_style_views:4,pinned_updates:true,sheet_back_forward:true});await context.close();
 }
 await writeFile(evidence+'/result.json',JSON.stringify(results,null,2));
}finally{await browser.close()}`
	cmd := exec.CommandContext(ctx, "node", "--input-type=module", "-e", script, a.URL, b.URL, evidence, ref)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
}

type workbenchMotionReader struct {
	executionWorkspaceReader
	adjacent task.Execution
}

type workbenchFilesCore struct{ *previewCore }

const workbenchSecondFile = "Sources\n1. Primary interview"

func (c workbenchFilesCore) DescribeArtifact(ctx context.Context, ref string) (artifact.Descriptor, error) {
	if ref == "artifact:sources" {
		return artifact.Descriptor{Name: "sources.txt", MediaType: "text/plain", ByteSize: int64(len(workbenchSecondFile))}, nil
	}
	return c.previewCore.DescribeArtifact(ctx, ref)
}

func (c workbenchFilesCore) OpenArtifact(ctx context.Context, ref string) (io.ReadCloser, error) {
	if ref == "artifact:sources" {
		return io.NopCloser(strings.NewReader(workbenchSecondFile)), nil
	}
	return c.previewCore.OpenArtifact(ctx, ref)
}

func (f workbenchMotionReader) Execution(ctx context.Context, id string) (task.ExecutionDetail, error) {
	if id == f.adjacent.ID {
		return task.ExecutionDetail{Execution: f.adjacent}, nil
	}
	return f.executionWorkspaceReader.Execution(ctx, id)
}

func (f workbenchMotionReader) Executions(context.Context, task.ListQuery) (task.ExecutionList, error) {
	return task.ExecutionList{Items: []task.Execution{f.value.Execution, f.adjacent}}, nil
}

func TestWorkbenchBrowserActionableTasksAndInlinePreview(t *testing.T) {
	if os.Getenv("STEWARD_TEST_APP_BROWSER") != "1" {
		t.Skip("run by browser gate")
	}
	body := []byte("Sources and notes\n<script>example</script>")
	fixture := workbenchMotionReader{executionWorkspaceReader: executionWorkspaceReader{value: task.ExecutionDetail{
		Execution: task.Execution{ID: "owned-root", TaskRef: "task:visible", Title: "Review the research", Status: "completed", Epoch: 1, NeedsAttention: true, AttentionReason: task.ExecutionReview, UpdatedAt: time.Now().UTC().Format(time.RFC3339)},
		Messages: []conversation.Message{{Role: "assistant", Sequence: 1, Content: []conversation.ContentPart{
			{Type: "text", Text: "I collected the primary sources."},
			{Type: "file", ArtifactRef: "artifact:research"},
			{Type: "file", ArtifactRef: "artifact:research"},
		}}},
	}}, adjacent: task.Execution{ID: "related-root", TaskRef: "task:related", Title: "Organize the research sources", Status: "running", Epoch: 1}}
	chat := []conversation.Message{{Role: "assistant", Sequence: 42, Content: []conversation.ContentPart{
		{Type: "text", Text: "The research is ready."}, {Type: "file", ArtifactRef: "artifact:research"}, {Type: "file", ArtifactRef: "artifact:sources"},
	}}}
	core := workbenchFilesCore{&previewCore{updatesCore: &updatesCore{allowed: true, status: "idle", messages: chat}, d: artifact.Descriptor{Name: "research-notes.txt", MediaType: "text/plain", ByteSize: int64(len(body))}, body: body}}
	server := httptest.NewServer(&Server{Core: core, Tasks: fixture, Workers: &workerReader{}, WebWorkbench: currentWorkbenchReader(t)})
	defer server.Close()

	evidence := os.Getenv("STEWARD_APP_BROWSER_EVIDENCE")
	if evidence == "" {
		evidence = t.TempDir()
	}
	evidence = filepath.Join(evidence, "workbench-actionable-tasks")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	script := `import {chromium} from '../../../guest-browser/node_modules/playwright-core/index.mjs';
import {mkdir} from 'node:fs/promises';
const [url,evidence]=process.argv.slice(1);
await mkdir(evidence,{recursive:true});
const browser=await chromium.launch({headless:true,...(process.env.STEWARD_BROWSER_EXECUTABLE?{executablePath:process.env.STEWARD_BROWSER_EXECUTABLE}:{})});
try{
 for(const width of [1440,390,320])for(const theme of ['light','dark']){
  const motion=width!==320&&theme==='light';
  const context=await browser.newContext({viewport:{width,height:900},colorScheme:theme,reducedMotion:motion?'no-preference':'reduce'});
  const page=await context.newPage();
  const errors=[];page.on('pageerror',error=>errors.push(error.message));
  await page.goto(url+'/');
  const composer=page.locator('form.control-composer-surface');
  await composer.waitFor();
  const workerTrigger=page.getByRole('button',{name:'Worker progress',exact:true});
  const [header,identity,actions]=await Promise.all([page.locator('.chat-topbar').boundingBox(),page.locator('.chat-identity').boundingBox(),page.locator('.chat-topbar .topbar-actions').boundingBox()]);
  if(!header||!identity||!actions||header.height>80||identity.x+identity.width>actions.x||actions.x+actions.width>width)throw Error('compact Chat header displaced its identity or controls');
  await composer.getByRole('textbox').fill('Keep this draft while inspecting activity.');
  await workerTrigger.click();
  const worker=page.getByRole('dialog',{name:'Worker progress',exact:true});
  await worker.getByRole('link',{name:/Research/}).waitFor();
  if((await worker.evaluate(node=>getComputedStyle(node).animationName==='control-sheet-enter'))!==motion)throw Error('Agent panel broke the shared motion preference');
  const workerGeometry=await worker.evaluate(async node=>{
   await Promise.all(node.getAnimations().map(animation=>animation.finished));
   const panel=node.getBoundingClientRect();
   return {top:panel.top,right:innerWidth-panel.right,bottom:innerHeight-panel.bottom,corner:parseFloat(getComputedStyle(node).borderTopRightRadius)};
  });
  const inset=width>760?12:0;
  if([workerGeometry.top,workerGeometry.right,workerGeometry.bottom].some(value=>Math.abs(value-inset)>1)||(workerGeometry.corner>0)!==(width>760))throw Error('Agent panel lost its responsive frame: '+JSON.stringify(workerGeometry));
  await worker.getByRole('button',{name:'Computer',exact:true}).click();
  const computer=page.locator('#computer-panel[open]');
  await computer.waitFor();
  if(await worker.isVisible())throw Error('Agent opened two sidebars');
  await computer.getByRole('button',{name:'Activity',exact:true}).click();
  await worker.waitFor();
  await worker.getByRole('button',{name:'Close Worker progress'}).click();
  if(await composer.getByRole('textbox').inputValue()!=='Keep this draft while inspecting activity.'||!await workerTrigger.evaluate(node=>node===document.activeElement))throw Error('Agent panel changed draft or focus');

  const delivery=page.getByRole('link',{name:'research-notes.txt',exact:true});
  if(!await delivery.getAttribute('href').then(href=>href.startsWith('/artifact?')))throw Error('conversation file lost its native download route');
  const fileReader=JSON.parse(await page.locator('#web-workbench-config').textContent()).revision;
  const receiptForChat=page.waitForResponse(response=>new URL(response.url()).pathname==='/artifact/preview');
  await delivery.press('Enter');
  const filesPane=page.getByRole('dialog',{name:'Delivered files',exact:true});
  const chatReceipt=await receiptForChat;
  if(!chatReceipt.ok()||new URL(chatReceipt.url()).searchParams.get('workbench_revision')!==fileReader)throw Error('conversation file lost its authorized preview revision');
  const previewBody=filesPane.locator('[data-chat-file-body]');
  await previewBody.getByText('<script>example</script>',{exact:false}).waitFor();
  if(await previewBody.locator('script').count()||await page.locator('#message-42 .artifact').count())throw Error('conversation preview ran markup or duplicated the attachment');
  await filesPane.getByRole('button',{name:'sources.txt',exact:true}).click();
  await previewBody.getByText('1. Primary interview',{exact:false}).waitFor();
  if((await filesPane.getByRole('link',{name:'Download'}).getAttribute('href')).includes('research')||page.url()!==url+'/')throw Error('switching files changed the conversation or kept the previous download');
  await page.screenshot({path:evidence+'/chat-files-'+theme+'-'+width+'.png'});
  await page.keyboard.press('Escape');
  await filesPane.waitFor({state:'hidden'});
  if(!await delivery.evaluate(node=>node===document.activeElement)||await composer.getByRole('textbox').inputValue()!=='Keep this draft while inspecting activity.')throw Error('file panel did not restore the original context');
  await page.goto(url+'/tasks?q=research');
  const toolbar=page.locator('.execution-list-toolbar');
  const search=toolbar.locator('form.control-search');
  const filters=toolbar.getByRole('button',{name:'Filters',exact:true});
  await filters.waitFor();
  await filters.press('Enter');
  const filtersMenu=page.getByRole('menu');
  await filtersMenu.and(page.locator(':not([data-starting-style])')).waitFor();
  if(await filtersMenu.getByRole('menuitemcheckbox',{name:'Needs me'}).count())throw Error('attention duplicated its toolbar filter');
  const menuDuration=await filtersMenu.evaluate(node=>parseFloat(getComputedStyle(node).transitionDuration));
  if((menuDuration>0)!==motion)throw Error('filter animation ignored the motion preference');
  await page.keyboard.press('Escape');
  await filtersMenu.waitFor({state:'hidden'});
  await filters.and(page.locator(':focus')).waitFor();
  const [field,menu]=await Promise.all([search.boundingBox(),filters.boundingBox()]);
  if(width>760&&Math.abs(field.y+field.height/2-menu.y-menu.height/2)>2)throw Error('search and filters are not aligned');
  if(width<=760&&(field.width<width-48||field.y<menu.y+menu.height))throw Error('mobile search field was compressed by the toolbar');
  const row=page.getByRole('listitem').filter({hasText:'Review the research'});
  await row.getByText('Review result',{exact:true}).waitFor();
  const outcome=await row.getByText('completed',{exact:true}).boundingBox();
  const [action,timestamp]=await Promise.all([row.getByText('Review result',{exact:true}).boundingBox(),row.locator('time').boundingBox()]);
  if(!outcome||!action||!timestamp||action.x+action.width>width||outcome.x+outcome.width>action.x||timestamp.x+timestamp.width>action.x)throw Error('the activity does not contain readable status, timestamp and action');
  if(await page.getByRole('table').count())throw Error('execution activities still render as a table');
  await toolbar.getByRole('link',{name:'Needs me',exact:true}).click();
  await page.waitForURL(address=>address.searchParams.get('q')==='research'&&address.searchParams.get('needs_me')==='1');
  await filters.press('Enter');
  await filtersMenu.getByRole('menuitemradio',{name:'Finished',exact:true}).press('Enter');
  await page.waitForURL(address=>address.searchParams.get('view')==='closed'&&address.searchParams.get('needs_me')==='1'&&address.searchParams.get('q')==='research');
  await toolbar.getByRole('link',{name:'Clear status filter',exact:true}).click();
  await page.waitForURL(address=>address.searchParams.get('view')==='all'&&address.searchParams.get('needs_me')==='1'&&address.searchParams.get('q')==='research');
  await toolbar.getByRole('link',{name:'Clear search',exact:true}).click();
  await page.waitForURL(address=>!address.searchParams.has('q')&&address.searchParams.get('needs_me')==='1');
  await search.getByRole('searchbox').fill('research');
  await search.getByRole('searchbox').press('Enter');
  await page.waitForURL(address=>address.searchParams.get('q')==='research'&&address.searchParams.get('needs_me')==='1');
  await toolbar.getByRole('link',{name:'Clear Needs me filter',exact:true}).click();
  await page.waitForURL(address=>address.searchParams.get('q')==='research'&&!address.searchParams.has('needs_me'));
  if(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth))throw Error('task list overflowed viewport');
  await page.screenshot({path:evidence+'/list-'+theme+'-'+width+'.png'});

  const opener=row.getByRole('link',{name:'Review the research',exact:true});
  await opener.press('Enter');
  const sheet=page.getByRole('dialog',{name:'Execution details'});
  await sheet.waitFor();
  if(await opener.getAttribute('aria-current')!=='page')throw Error('the inspected activity is not selected');
  if((await sheet.evaluate(node=>getComputedStyle(node).animationName==='control-sheet-enter'))!==motion)throw Error('sheet animation ignored the motion preference');
  if(width>760&&!await filters.evaluate(node=>{
   const box=node.getBoundingClientRect();
   return node.contains(document.elementFromPoint(box.x+box.width/2,box.y+box.height/2));
  }))throw Error('execution details covered the list filters');
  const file=sheet.locator('details[data-execution-file-preview]');
  if(await file.count()!==1||await sheet.locator('.task-delivery .artifact').count())throw Error('delivery reference was lost or repeated');
  const result=sheet.getByText('I collected the primary sources.',{exact:true});
  const [fileBox,resultBox]=await Promise.all([file.boundingBox(),result.boundingBox()]);
  if(fileBox.y>=resultBox.y)throw Error('the file did not lead the delivery');
  const revision=JSON.parse(await page.locator('#web-workbench-config').textContent()).revision;
  const preview=page.waitForResponse(response=>new URL(response.url()).pathname==='/artifact/preview');
  await file.locator('summary').click();
  const receipt=await preview;
  if(!receipt.ok()||new URL(receipt.url()).searchParams.get('workbench_revision')!==revision)throw Error('preview lost its retained reader');
  const text=file.locator('pre');await text.waitFor();
  if((await text.evaluate(node=>getComputedStyle(node).animationName==='control-inline-reveal'))!==motion)throw Error('preview animation ignored the motion preference');
  if(!(await text.textContent()).includes('<script>example</script>')||await file.locator('script').count()||!page.url().includes('/tasks/executions/'))throw Error('artifact preview navigated or ran artifact markup');
  const shown=await file.locator('pre').elementHandle();
  await page.waitForResponse(response=>new URL(response.url()).searchParams.get('view')==='/tasks/executions/owned-root');
  if(!await shown.evaluate(node=>node.isConnected))throw Error('live update removed the open preview');
  await page.screenshot({path:evidence+'/preview-'+theme+'-'+width+'.png'});
  const detail=sheet.locator('#execution-detail');
  for(const [button,title,sign] of [['Next execution','Organize the research sources',1],['Previous execution','Review the research',-1]]){
   await sheet.getByRole('button',{name:button,exact:true}).press('Enter');
   await sheet.getByRole('heading',{name:title,exact:true}).waitFor();
   const start=await detail.evaluate(node=>({
    name:getComputedStyle(node).animationName,
    offset:parseFloat(getComputedStyle(node).getPropertyValue('--sheet-step-offset')),
   }));
   if(motion?(start.name!=='control-sheet-step'||Math.sign(start.offset)!==sign):start.name!=='none')throw Error('record switch lost direction or reduced-motion support');
   if(await sheet.count()!==1||await page.locator('[data-execution-open][aria-current=page]').textContent().then(text=>!text.includes(title)))throw Error('record switch lost the selected activity or created another drawer');
  }
  await page.keyboard.press('Escape');
  await sheet.waitFor({state:'detached'});
  await page.waitForURL(address=>address.pathname==='/tasks'&&address.searchParams.get('q')==='research');
  if(!await opener.evaluate(node=>node===document.activeElement&&!node.hasAttribute('aria-current'))||errors.length)throw Error('close did not restore focus or page raised an error '+errors.join('\n'));
  await context.close();
 }
}finally{await browser.close()}`
	cmd := exec.CommandContext(ctx, "node", "--input-type=module", "-e", script, server.URL, evidence)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
}
