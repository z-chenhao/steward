// Document-level reading state, independent of the Agent or transport.
// Content growth must not erase follow intent; upward input and text selection
// must cancel it before any queued resize callback can move the viewport.
export function createChatScroll(content:HTMLElement,changed:()=>void,onRead?:()=>void){
 let following=nearBottom(),escaped=false,lastTop=scrollY,frame=0,disposed=false,scrollbar=false,touchY:number|undefined;
 const interacting=()=>!!document.activeElement?.closest('.intelligent-widget,.openintelligentui-native,.rich-answer-form')||!!window.getSelection()?.toString();
 function nearBottom(){return scrollY+innerHeight>=document.documentElement.scrollHeight-100}
 const cancel=()=>{following=false;escaped=true;cancelAnimationFrame(frame);frame=0};
 const readHistory=()=>{cancel();onRead?.()};
 const toBottom=()=>{following=true;escaped=false;window.scrollTo({top:document.documentElement.scrollHeight,behavior:'instant'});lastTop=scrollY};
 // Shrinking content can clamp scrollY without a reading gesture. Compare
 // against the previous position clamped to the current scrollable range.
 const movedUp=()=>scrollY<Math.min(lastTop,Math.max(0,document.documentElement.scrollHeight-innerHeight))-1;
 const queueFollow=()=>{
  if(!following||interacting()||disposed||document.visibilityState!=='visible')return;
  cancelAnimationFrame(frame);frame=requestAnimationFrame(()=>{frame=0;if(following&&!interacting()&&!disposed)toBottom()});
 };
 const resize=()=>{lastTop=scrollY;changed();queueFollow()};
 // A document may clamp and recover its height before a scroll event arrives.
 // Only a real scrollbar gesture can make that event leave the latest turn.
 const scroll=()=>{
  if(movedUp()){
   if(scrollbar)readHistory();else queueFollow();
  }else if(!escaped&&nearBottom())following=true;
  lastTop=scrollY;
 };
 const pointerDown=(event:PointerEvent)=>{scrollbar=event.button===0&&event.target===document.documentElement};
 const pointerEnd=()=>{if(scrollbar&&movedUp())readHistory();scrollbar=false};
 const hashChange=()=>{if(location.hash)readHistory()};
 const wheel=(event:WheelEvent)=>{if(event.deltaY<0)readHistory();else if(event.deltaY>0)escaped=false};
 const key=(event:KeyboardEvent)=>{
  const target=event.target instanceof Element?event.target:null;
  if(event.altKey||target?.closest('input,textarea,select,[contenteditable]'))return;
  if(event.ctrlKey||event.metaKey){
   const from=event.ctrlKey?'Home':'ArrowUp',to=event.ctrlKey?'End':'ArrowDown';
   if(event.key===from)readHistory();else if(event.key===to)escaped=false;
   return;
  }
  if(event.key===' '&&!target?.closest('button,summary,[role=button]')){
   if(event.shiftKey)readHistory();else escaped=false;
  }else if(['ArrowUp','PageUp','Home'].includes(event.key))readHistory();
  else if(['ArrowDown','PageDown','End'].includes(event.key))escaped=false;
 };
 const touchStart=(event:TouchEvent)=>{touchY=event.touches[0]?.clientY};
 const touchMove=(event:TouchEvent)=>{const y=event.touches[0]?.clientY;if(y!==undefined&&touchY!==undefined){if(y>touchY+1)readHistory();else if(y<touchY-1)escaped=false}touchY=y};
 const selection=()=>{if(window.getSelection()?.toString())readHistory()};
 // The fixed composer changes the thread's bottom padding as the draft grows.
 const observer=new ResizeObserver(resize);observer.observe(content,{box:'border-box'});
 window.addEventListener('scroll',scroll,{passive:true});window.addEventListener('pointerdown',pointerDown);window.addEventListener('pointerup',pointerEnd);window.addEventListener('mouseup',pointerEnd);window.addEventListener('pointercancel',pointerEnd);window.addEventListener('hashchange',hashChange);window.addEventListener('wheel',wheel,{passive:true});
 window.addEventListener('keydown',key);window.addEventListener('touchstart',touchStart,{passive:true});window.addEventListener('touchmove',touchMove,{passive:true});document.addEventListener('selectionchange',selection);
 return {
  isFollowing:()=>following&&!interacting(),
  toBottom,readHistory,
  dispose(){disposed=true;cancel();observer.disconnect();window.removeEventListener('scroll',scroll);window.removeEventListener('pointerdown',pointerDown);window.removeEventListener('pointerup',pointerEnd);window.removeEventListener('mouseup',pointerEnd);window.removeEventListener('pointercancel',pointerEnd);window.removeEventListener('hashchange',hashChange);window.removeEventListener('wheel',wheel);window.removeEventListener('keydown',key);window.removeEventListener('touchstart',touchStart);window.removeEventListener('touchmove',touchMove);document.removeEventListener('selectionchange',selection)},
 };
}
