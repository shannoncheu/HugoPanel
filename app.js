import {createApp, nextTick} from 'vue/dist/vue.esm-bundler.js'
import {EditorView,basicSetup} from 'codemirror'
import {markdown} from '@codemirror/lang-markdown'
let view,timer,queue=Promise.resolve()
async function hash(s){return Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256',new TextEncoder().encode(s))),v=>v.toString(16).padStart(2,'0')).join('')}
import {h} from 'vue'
import {undo,redo} from '@codemirror/commands'
import MarkdownIt from 'markdown-it'
import {Files,FilePenLine,History,FileText,Search,SunMoon,SlidersHorizontal,Columns2,Maximize2,Minimize2,Undo2,Redo2,Heading1,Heading2,Heading3,Bold,Italic,Strikethrough,Code,Link2,Image,List,ListOrdered,ListChecks,TextQuote,SquareCode,Table2,Minus,FoldVertical} from 'lucide'
const icons={Files,FilePenLine,History,FileText,Search,SunMoon,SlidersHorizontal,Columns2,Maximize2,Minimize2,Undo2,Redo2,Heading1,Heading2,Heading3,Bold,Italic,Strikethrough,Code,Link2,Image,List,ListOrdered,ListChecks,TextQuote,SquareCode,Table2,Minus,FoldVertical}
const Icon={props:['name'],render(){return h('svg',{class:'i',viewBox:'0 0 24 24',fill:'none',stroke:'currentColor','stroke-width':1.75,'stroke-linecap':'round','stroke-linejoin':'round'},icons[this.name].map(([t,a])=>h(t,a)))}}
const md=new MarkdownIt({html:false,linkify:false})
md.renderer.rules.image=(tokens,i)=>'〔图片 · '+md.utils.escapeHtml(tokens[i].content)+'〕'
md.renderer.rules.link_open=()=>'<span class="link">'
md.renderer.rules.link_close=()=>'</span>'
const sortPosts=ps=>ps.sort((a,b)=>b.Date.localeCompare(a.Date))
let draw
function initial(){return {front:'',startBody:'',focus:false,split:false,showMeta:false,previewReady:false,count:0,rendered:'',tagPublish:false,tagSaving:false,tagText:'',tagError:'',selected:[],
groups:[['Undo2','Redo2'],['Heading1','Heading2','Heading3'],['Bold','Italic','Strikethrough','Code'],['Link2','Image'],['List','ListOrdered','ListChecks','TextQuote'],['SquareCode','Table2','Minus','FoldVertical']],
labels:{Undo2:'撤销',Redo2:'重做',Heading1:'一级标题',Heading2:'二级标题',Heading3:'三级标题',Bold:'加粗 Ctrl+B',Italic:'斜体 Ctrl+I',Strikethrough:'删除线',Code:'行内代码',Link2:'链接',Image:'图片地址',List:'无序列表',ListOrdered:'有序列表',ListChecks:'任务列表',TextQuote:'引用',SquareCode:'代码块',Table2:'表格',Minus:'分隔线',FoldVertical:'折叠详情'}}}
function withTags(front,tags){
 const toml=front.startsWith('+++\n')
 if(!toml&&!front.startsWith('---\n'))throw Error('请先在属性中检查文章头部。')
 const value=JSON.stringify(tags)
 const lines=front.split('\n')
 let index=1,found=false
 const end=lines.indexOf(toml?'+++':'---',1)
 if(end<0)throw Error('请先补全文章属性。')
 for(let i=1;i<end;i++){
  if(toml&&/^\s*\[/.test(lines[i]))break
  const prefix=lines[i].match(toml?/^\s*(?:tags|"tags"|'tags')\s*=\s*/i:/^(?:tags|"tags"|'tags')\s*:\s*/i)
  if(!prefix)continue
  index=i;found=true
  const rest=lines[i].slice(prefix[0].length)
  let stop=i,comment=''
  if(rest.startsWith('[')){
   let content=rest
   while(!/\]\s*(?:#.*)?$/.test(content)&&stop+1<end)content+='\n'+lines[++stop]
   const match=content.match(/\](\s*(?:#.*)?)$/)
   if(!match)throw Error('请先检查 tags 数组。')
   comment=match[1]
  }else if(!toml&&/^(#.*)?$/.test(rest)){
   comment=rest?' '+rest:''
   while(stop+1<end&&/^\s*-\s+/.test(lines[stop+1]))stop++
  }else throw Error('请在属性中将 tags 改为数组格式。')
  lines.splice(index,stop-index+1,prefix[0]+(prefix[0].endsWith(' ')?'':' ')+value+comment)
  break
 }
 if(!found)lines.splice(1,0,(toml?'tags = ':'tags: ')+value)
 return lines.join('\n')
}
const tagActions={
 async chooseTags(publish){
  if(this.busy||!await this.save())return
  this.tagPublish=publish;this.tagError='';this.tagText='';this.selected=[...this.post.Tags||[]]
  this.$refs.tagsDialog.showModal();this.$refs.tagBox.focus()
 },
 flipTag(t){this.selected=this.selected.includes(t)?this.selected.filter(x=>x!==t):[...this.selected,t];this.tagText='';this.tagError=''},
 addTag(){
  const t=this.tagText.trim()
  if(!t)return
  const existing=[...this.tags,...this.selected].find(x=>x.toLowerCase()===t.toLowerCase())||t
  if(!this.selected.includes(existing))this.selected.push(existing)
  this.tagText='';this.tagError=''
 },
 async applyTags(){
  if(this.tagSaving)return
  this.addTag()
  this.tagSaving=true
  try{
   if(JSON.stringify(this.post.Tags||[])!==JSON.stringify(this.selected)){
    this.front=withTags(this.front,this.selected)
    if(!await this.save())throw Error(this.err||'标签暂存失败，请重试。')
   }
   this.$refs.tagsDialog.close()
   if(this.tagPublish)await this.publish()
  }catch(e){this.tagError=e.message}
  finally{this.tagSaving=false}
 }
}

const actions={...tagActions,
prepare(){let s=this.post.Text.replaceAll('\r\n','\n'),m=s.match(/^(\+\+\+|---)\n[\s\S]*?\n\1(?:\n|$)/);this.front=m?.[0]||'';this.originalFront=this.front;this.rawFront=this.post.Text.match(/^(\+\+\+|---)\r?\n[\s\S]*?\r?\n\1(?:\r?\n|$)/)?.[0]||'';this.startBody=s.slice(this.front.length);this.showMeta=this.post.Title==='未命名文章';this.rendered=''},
changed(){this.status='待暂存';clearTimeout(timer);timer=setTimeout(()=>this.save(),1700);clearTimeout(draw);draw=setTimeout(()=>this.renderBody(),160)},
toggleSplit(){this.split=!this.split;this.renderBody();nextTick(()=>view?.requestMeasure())},
renderBody(){if(!view)return;const body=view.state.doc.toString();this.count=body.replace(/\s/g,'').length;if(this.split)this.rendered=md.render(body).replaceAll('&lt;details&gt;','<details>').replaceAll('&lt;/details&gt;','</details>').replaceAll('&lt;summary&gt;','<summary>').replaceAll('&lt;/summary&gt;','</summary>')},
tool(name){
if(!view)return
if(name==='Undo2'||name==='Redo2'){(name==='Undo2'?undo:redo)(view);view.focus();return}
let {from,to}=view.state.selection.main,doc=view.state.doc
const lines={Heading1:'# ',Heading2:'## ',Heading3:'### ',List:'- ',ListOrdered:'1. ',ListChecks:'- [ ] ',TextQuote:'> '}
let text=doc.sliceString(from,to),a='',b='',insert,anchor,head
if(lines[name]){
from=doc.lineAt(from).from;to=doc.lineAt(Math.max(from,to-1)).to
const prefix=lines[name],rows=doc.sliceString(from,to).split('\n'),remove=rows.every(r=>r.startsWith(prefix))
insert=rows.map((r,i)=>remove?r.slice(prefix.length):(name==='ListOrdered'?(i+1)+'. ':prefix)+(name.startsWith('Heading')?r.replace(/^#{1,6} /,''):r)).join('\n');anchor=head=from+insert.length
}else{
let code=String.fromCharCode(96)
const pairs={Bold:['**','**','粗体'],Italic:['*','*','斜体'],Strikethrough:['~~','~~','删除线'],Code:[code,code,'代码'],Link2:['[','](https://)','链接文字'],Image:['![','](https://)','图片描述'],SquareCode:[code.repeat(3)+'\n','\n'+code.repeat(3),'代码'],Table2:['','','| 项目 | 内容 |\n| --- | --- |\n| 示例 | 数据 |'],Minus:['','','---'],FoldVertical:['<details>\n<summary>展开查看</summary>\n\n','\n\n</details>','详情']}
let sample;[a,b,sample]=pairs[name]
if(['SquareCode','Table2','Minus','FoldVertical'].includes(name)){if(doc.lineAt(from).from!==from)a='\n\n'+a;b+='\n\n'}
if(['Table2','Minus'].includes(name)){from=to;text='';a='\n\n'}
text=text||sample;insert=a+text+b;anchor=from+a.length;head=anchor+text.length
if(name==='Link2'||name==='Image'){anchor=head+2;head=anchor+8}
}
view.dispatch({changes:{from,to,insert},selection:{anchor,head},scrollIntoView:true});view.focus()
}
}

const app=createApp({
data:()=>({...initial(),posts:[],token:'',post:null,status:'',err:'',page:'',tab:'全部文章',q:'',expanded:false,busy:false,history:[]}),
computed:{
tags(){return [...new Set(this.posts.flatMap(p=>p.Tags||[]))]},
filtered(){return this.posts.filter(p=>(this.tab!=='草稿箱'||p.Pending||p.Draft)&&[p.Title,p.File,...p.Tags||[]].join(' ').toLowerCase().includes(this.q.toLowerCase()))}
},
async mounted(){
const s=window.panelStatus
delete window.panelStatus
this.token=s.token
if(s.posts)this.posts=sortPosts(s.posts)
else await this.refresh()
window.addEventListener('keydown',e=>{if(this.$refs.tagsDialog?.open)return;if((e.metaKey||e.ctrlKey)&&this.token){if(this.post&&!this.page&&['b','i'].includes(e.key)){e.preventDefault();this.tool(e.key==='b'?'Bold':'Italic')}if(e.key==='s'){e.preventDefault();this.save()}if(e.key==='k'){e.preventDefault();this.search()}}})
window.onbeforeunload=e=>{if(this.dirty()){e.preventDefault();e.returnValue=''}}
},
methods:{...actions,
theme(){localStorage.dark=document.body.classList.toggle('dark')},
async api(path,body={},rev=''){
try{let r=await fetch('/api/'+path,{method:'POST',headers:{'Content-Type':'application/json','X-CSRF':this.token,'X-Revision':rev},body:JSON.stringify(body)});let v=await r.json();if(!r.ok)throw Error(v.error);this.err='';return v}catch(e){this.err=e.message;return null}},

async logout(){if(await this.save()&&await this.api('logout'))location.reload()},
async refresh(){let ps=await this.api('list');if(ps)this.posts=ps.sort((a,b)=>b.Date.localeCompare(a.Date))},
async go(t,q=''){if(this.busy||!await this.save())return;view?.destroy();view=null;this.post=null;this.focus=false;this.page='';this.status='';this.expanded=false;this.tab=t;this.q=q;if(t==='构建记录')this.history=await this.api('history')||[]},
async search(){await this.go('全部文章');await nextTick();document.querySelector('#search')?.focus()},
async create(){if(!this.busy&&await this.save()){let p=await this.api('new');if(p){this.posts.unshift(p);await this.open(p)}}},
async open(p){if(this.busy||!await this.save())return;view?.destroy();this.page='';this.post=this.posts.find(x=>x.File===p.File)||p;this.expanded=false;this.page='';this.prepare();this.status=this.post.Pending?'已暂存':'';await nextTick()
view=new EditorView({doc:this.startBody,parent:document.querySelector('#editor'),extensions:[basicSetup,markdown(),EditorView.lineWrapping,EditorView.updateListener.of(u=>{if(u.docChanged)this.changed()})]});this.renderBody();window.scrollTo(0,0)},
body(){const nl=this.post.Text.match(/\r?\n/)?.[0]||'\n';return (this.front===this.originalFront?this.rawFront:this.front.replaceAll('\n',nl))+view.state.doc.toString().replaceAll('\n',nl)},
dirty(){return !!(view&&this.post&&this.body()!==this.post.Text)},
wrap(a,b=a){let r=view.state.selection.main;view.dispatch({changes:{from:r.from,to:r.to,insert:a+view.state.sliceDoc(r.from,r.to)+b}});view.focus()},
update(p){this.post=p;let i=this.posts.findIndex(x=>x.File===p.File);if(i>=0)this.posts[i]=p},
save(){clearTimeout(timer);queue=queue.then(async()=>{if(!this.dirty())return true;this.status='暂存中';let p=await this.api('save',{...this.post,Text:this.body()},await hash(this.post.Text));if(!p){this.status='暂存失败';return false}this.update(p);this.status=this.dirty()?'待暂存':'已暂存';return !this.dirty()});return queue},
async preview(){if(this.page){this.page='';this.previewReady=false;return}if(!this.busy&&await this.save()){this.busy=true;let h=await this.api('preview',this.post,await hash(this.post.Text));this.busy=false;if(h&&!this.dirty()){this.previewReady=false;const dark=document.body.classList.contains('dark');const tint=dark?'#e6e5ed':'#282730';const paper=dark?'#202025':'#ffffff';const themeCss='<style>html,body{background:'+paper+' !important;color:'+tint+' !important}body{min-height:0 !important;margin:0 auto !important}</style>';const parsed=new DOMParser().parseFromString(h,'text/html');parsed.querySelectorAll('script,iframe,object,embed').forEach(n=>n.remove());this.page=parsed.body?.innerHTML||''}}},
async publish(){if(this.busy||!await this.save())return;this.busy=true;this.status='构建中';let p=await this.api('publish',this.post,await hash(this.post.Text));this.busy=false;this.status=p?'测试站已发布':'发布失败';if(p)this.update(p)}
}
})
app.component('icon',Icon);app.mount('#app')

