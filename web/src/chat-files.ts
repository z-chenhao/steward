import {readFilePreview} from './components/ui/file-preview';
import {connectWorkspacePanel} from './workspace-panels';
import {workbenchClient,workbenchText as t} from './workbench-client';

export function enhanceChatFiles(){
 const recipe=workbenchClient();
 const panel=document.querySelector<HTMLDialogElement>('#chat-files-panel');
 const thread=document.getElementById('conversation-messages');
 if(!recipe||!recipe.policy.artifact_preview||!panel||!thread)return;
 const name=panel.querySelector<HTMLElement>('[data-chat-file-name]')!;
 const download=panel.querySelector<HTMLAnchorElement>('[data-chat-file-download]')!;
 const body=panel.querySelector<HTMLElement>('[data-chat-file-body]')!;
 const picker=panel.querySelector<HTMLElement>('[data-chat-file-picker]')!;
 let pending:AbortController|undefined;
 const stop=()=>{
  pending?.abort();pending=undefined;
  body.replaceChildren();picker.replaceChildren();name.textContent='';
  download.removeAttribute('href');
 };
 const {openFrom,dismiss}=connectWorkspacePanel(panel,()=>{},stop);
 const select=async(file:HTMLAnchorElement,button?:HTMLButtonElement)=>{
  pending?.abort();
  const request=new AbortController();
  pending=request;
  const filename=file.dataset.chatFilePreview??'';
  name.textContent=filename;
  download.href=file.href;
  for(const peer of picker.querySelectorAll('button'))peer.setAttribute('aria-pressed',String(peer===button));
  const status=document.createElement('p');
  status.setAttribute('role','status');
  status.textContent=t('Loading preview…');
  body.replaceChildren(status);
  try{
   const href=file.dataset.chatFilePreviewUrl;
   if(!href)throw Error('preview unavailable');
   const preview=await readFilePreview(href,filename,request.signal);
   if(!request.signal.aborted&&panel.open)body.replaceChildren(preview);
  }catch{
   if(!request.signal.aborted&&panel.open)status.textContent=t('Preview unavailable');
  }
 }
 thread.addEventListener('click',event=>{
  if(event.defaultPrevented||event.button!==0||event.ctrlKey||event.metaKey||event.shiftKey||event.altKey)return;
  const source=(event.target as Element|null)?.closest<HTMLAnchorElement>('a[data-chat-file-preview]');
  if(!source)return;
  event.preventDefault();
  const href=source.getAttribute('href');
  const key=source.closest<HTMLElement>('[data-live-key]')?.dataset.liveKey;
  const files=[...source.closest('[data-chat-files]')!.querySelectorAll<HTMLAnchorElement>('a[data-chat-file-preview]')];
  const buttons=files.length>1?files.map(file=>{
   const button=document.createElement('button');
   button.type='button';button.textContent=file.dataset.chatFilePreview??'';
   button.addEventListener('click',()=>void select(file,button));
   return button;
  }):[];
  picker.replaceChildren(...buttons);
  openFrom(source,()=>thread.querySelector<HTMLElement>(`[data-live-key="${CSS.escape(key??'')}"] a[data-chat-file-preview][href="${CSS.escape(href??'')}"]`)??undefined);
  void select(source,buttons[files.indexOf(source)]);
 });
 window.addEventListener('pagehide',dismiss);
}
