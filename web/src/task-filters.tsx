import {workbenchText,workbenchClient} from './workbench-client';
import {createRoot} from 'react-dom/client';
import {flushSync} from 'react-dom';
import {FilterMenu} from './components/ui/action-menu';

export function enhanceTaskFilters(){
 if(workbenchClient()===false)return;
 const host=document.querySelector<HTMLElement>('[data-task-filters]');
 const fallback=host?.querySelector<HTMLDetailsElement>('[data-task-filter-fallback]');
 const mount=host?.querySelector<HTMLElement>('[data-task-filter-mount]');
 const status=fallback?.querySelector<HTMLSelectElement>('select[name=view]');
 if(!fallback||!mount||!status)return;
 const statusOnly=host?.hasAttribute('data-task-status-only')??false;
 const attention=fallback.querySelector<HTMLInputElement>('input[name=needs_me]');
 const pinnedAttention=attention?.type==='hidden'?attention.value==='1':attention?.checked??false;
 const listQuery=new URLSearchParams(location.search);
 const navigate=(view:string,checked:boolean)=>{
  const query=new URLSearchParams(listQuery);query.delete('cursor');query.delete('feedback_before');query.set('view',view);
  if(checked)query.set('needs_me','1');else query.delete('needs_me');
  location.assign('/tasks?'+query.toString());
 };
 const checkbox=statusOnly?undefined:{checked:pinnedAttention,label:workbenchText('Needs me'),onChange:(checked:boolean)=>navigate(status.value,checked)};
 flushSync(()=>createRoot(mount).render(<FilterMenu value={status.value} options={[...status.options].map(option=>({value:option.value,label:option.label}))} quiet={statusOnly} checkbox={checkbox} onValueChange={value=>navigate(value,pinnedAttention)}/>));
 fallback.hidden=true;
}
