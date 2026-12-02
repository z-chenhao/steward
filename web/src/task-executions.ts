import {readFilePreview} from './components/ui/file-preview';
import {createSideSheet} from './components/ui/sheet';
import {enhanceProjections,releaseProjections} from './projections';
import {watchExecutionDetail} from './live-updates';
import {workbenchText as t,workbenchClient,workbenchHeaders,workbenchResponse} from './workbench-client';

// Execution inspection uses the same non-modal shell as Developer Trace.
// Configuration, approvals and feedback keep their native controlled pages.
export function enhanceTaskExecutions(){
 const list=document.querySelector<HTMLElement>('[data-execution-list]');
 const recipe=workbenchClient();
 if(recipe===false)return;
 if(recipe?.policy.artifact_preview)enhanceExecutionFiles();
 if(!list||recipe&&!recipe.policy.execution_sheet)return;
 let sheet:ReturnType<typeof createSideSheet>|null=null;
 let pending:AbortController|null=null;
 const region=list.querySelector('#ongoing-work');
 let selectedPath='';
 let opener:HTMLAnchorElement|null=null;
 const shortcuts=()=>Array.from(list.querySelectorAll<HTMLAnchorElement>('[data-execution-open]'));
 const syncSelection=()=>{
  for(const link of shortcuts()){
   if(selectedPath&&link.pathname===selectedPath)link.setAttribute('aria-current','page');
   else link.removeAttribute('aria-current');
  }
 };
 const rows=new MutationObserver(syncSelection);
 let stopUpdates=()=>{};
 const dismiss=()=>{
  pending?.abort();pending=null;stopUpdates();rows.disconnect();
  selectedPath='';syncSelection();
  if(sheet){
   releaseProjections(sheet.body);sheet.dispose();sheet=null;
   if(opener&&!opener.isConnected)shortcuts().find(link=>link.href===opener!.href)?.focus({preventScroll:true});
  }
  opener=null;
 };
 async function select(url:URL,push:boolean,step?:'previous'|'next'){
  pending?.abort();const controller=new AbortController();pending=controller;
  try{
   const response=await fetch(url,{credentials:'same-origin',cache:'no-store',signal:controller.signal,headers:{...workbenchHeaders(),Accept:'text/html'}});
   workbenchResponse(response);
   if(!response.ok)throw new Error('execution read unavailable');
   const parsed=new DOMParser().parseFromString(await response.text(),'text/html');
   const next=parsed.querySelector<HTMLElement>('#execution-detail');
   if(controller.signal.aborted)return;
   if(!next)throw new Error('invalid execution view');
   stopUpdates();
   if(!sheet){
    const active=document.activeElement;
    opener=active instanceof HTMLAnchorElement&&active.matches('[data-execution-open]')?active:null;
    sheet=createSideSheet(t('Execution details'),()=>{
     const depth=history.state?.executionSheetDepth;
     if(typeof depth==='number'&&depth>0)history.go(-depth);else dismiss();
    },{modal:false,storageKey:'steward.execution.peek-width.v1',previousLabel:t('Previous execution'),nextLabel:t('Next execution')});
    if(region)rows.observe(region,{childList:true});
   }
   selectedPath=url.pathname;syncSelection();
   if(step&&sheet.dialog.open)next.dataset.sheetStep=step;
   releaseProjections(sheet.body);sheet.body.replaceChildren(next);sheet.body.scrollTop=0;
   sheet.title.textContent=t('Execution details');sheet.full.href=url.href;
   const links=shortcuts();
   const index=links.findIndex(link=>new URL(link.href).pathname===url.pathname);
   sheet.previous.hidden=false;sheet.next.hidden=false;
   sheet.previous.disabled=index<=0;sheet.next.disabled=index<0||index>=links.length-1;
   sheet.previous.onclick=()=>{if(index>0)void select(new URL(links[index-1].href),true,'previous')};
   sheet.next.onclick=()=>{if(index>=0&&index+1<links.length)void select(new URL(links[index+1].href),true,'next')};
   stopUpdates=watchExecutionDetail(next,url.pathname);enhanceProjections(next);sheet.open();
   if(push&&url.href!==location.href)history.pushState({executionSheetDepth:(history.state?.executionSheetDepth??0)+1},'',url);
  }catch{if(!controller.signal.aborted)location.assign(url)}
  finally{if(pending===controller)pending=null}
 }
 document.addEventListener('click',event=>{
  if(!(event instanceof MouseEvent)||event.button!==0||event.ctrlKey||event.metaKey||event.shiftKey||event.altKey)return;
  const target=event.target as Element|null;
  let anchor=target?.closest<HTMLAnchorElement>('[data-execution-open],.control-sheet .execution-history a,.control-sheet .execution-heading a,[data-execution-refresh]');
  if(!anchor&&(!recipe||recipe.policy.row_open)&&!target?.closest('a,button,input,select,textarea,label,summary,[role=button],[contenteditable]')){
   if(window.getSelection()?.toString())return;
   anchor=target?.closest('tr[data-execution-row]')?.querySelector<HTMLAnchorElement>('[data-execution-open]');
   anchor?.focus({preventScroll:true});
  }
  if(!anchor||anchor.target||anchor.download)return;
  const url=new URL(anchor.href);
  if(url.origin!==location.origin||!url.pathname.startsWith('/tasks/executions/'))return;
  if(anchor.classList.contains('control-activity-link'))anchor.focus({preventScroll:true});
  event.preventDefault();void select(url,true);
 });
 window.addEventListener('popstate',()=>{if(!history.state?.executionSheetDepth)dismiss();else if(location.pathname.startsWith('/tasks/executions/'))void select(new URL(location.href),false)});
 window.addEventListener('pageshow',event=>{if(event.persisted&&history.state?.executionSheetDepth)void select(new URL(location.href),false)});
 window.addEventListener('pagehide',dismiss);
}

function enhanceExecutionFiles(){
 const requests=new WeakMap<HTMLDetailsElement,AbortController>();
 document.addEventListener('toggle',event=>{
  const details=event.target;
  if(!(details instanceof HTMLDetailsElement)||!details.matches('#execution-detail details[data-execution-file-preview]'))return;
  requests.get(details)?.abort();
  const content=details.querySelector<HTMLElement>('[data-execution-file-content]');
  const link=details.querySelector<HTMLAnchorElement>('a[href^="/artifact/preview?"]');
  if(!content||!link)return;
  content.replaceChildren();
  if(!details.open)return;
  const request=new AbortController();
  requests.set(details,request);
  const status=document.createElement('p');
  status.setAttribute('role','status');
  status.textContent=t('Loading preview…');
  content.append(status);
  void renderExecutionFile(details,link,content,status,request.signal);
 },true);
}

async function renderExecutionFile(details:HTMLDetailsElement,link:HTMLAnchorElement,content:HTMLElement,status:HTMLElement,signal:AbortSignal){
 const current=()=>!signal.aborted&&details.open&&details.isConnected;
 try{
  const name=details.querySelector('summary')?.textContent?.trim()??'';
  const preview=await readFilePreview(link.dataset.executionPassivePreview??link.href,name,signal);
  if(current())content.replaceChildren(preview);
 }catch{
  if(current())status.textContent=t('Preview unavailable');
 }
}
