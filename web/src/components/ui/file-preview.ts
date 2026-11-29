// The Host serves passive, size-bounded previews. Text must remain literal.
export async function readFilePreview(href:string,name:string,signal:AbortSignal):Promise<HTMLElement>{
 const response=await fetch(href,{credentials:'same-origin',cache:'no-store',redirect:'error',signal});
 if(!response.ok)throw Error('preview unavailable');
 const type=response.headers.get('Content-Type')?.split(';',1)[0];
 if(type==='text/plain'){
  const text=document.createElement('pre');
  text.textContent=await response.text();
  return text;
 }
 if(type==='image/png'||type==='image/jpeg'){
  const image=document.createElement('img');
  image.alt=name;
  const url=URL.createObjectURL(await response.blob());
  try{
   image.src=url;
   await image.decode();
  }finally{URL.revokeObjectURL(url)}
  return image;
 }
 throw Error('unsupported preview');
}
