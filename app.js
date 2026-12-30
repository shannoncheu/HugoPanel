import {createApp, nextTick, h} from 'vue/dist/vue.esm-bundler.js'
import {EditorView, keymap, highlightActiveLine, drawSelection, dropCursor} from '@codemirror/view'
import {history, defaultKeymap, historyKeymap, undo, redo} from '@codemirror/commands'
import {syntaxHighlighting, defaultHighlightStyle, bracketMatching, indentOnInput} from '@codemirror/language'
import {markdown} from '@codemirror/lang-markdown'
import MarkdownIt from 'markdown-it'
import {Files,FilePenLine,History,FileText,Search,SunMoon,SlidersHorizontal,Columns2,Maximize2,Minimize2,Undo2,Redo2,Heading1,Heading2,Heading3,Bold,Italic,Strikethrough,Code,Link2,Image,List,ListOrdered,ListChecks,TextQuote,SquareCode,Table2,Minus,FoldVertical} from 'lucide'
import {splitFrontmatter,assembleBody,withTags,applyTool,renderMarkdown,sanitizePreviewDoc,sortPosts,dedupeTags,countTags,filterPosts,addTagToList,removeTagFromList} from './editor.js'

let view,timer,draw,queue=Promise.resolve()
async function hash(s){return Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256',new TextEncoder().encode(s))),v=>v.toString(16).padStart(2,'0')).join('')}
const icons={Files,FilePenLine,History,FileText,Search,SunMoon,SlidersHorizontal,Columns2,Maximize2,Minimize2,Undo2,Redo2,Heading1,Heading2,Heading3,Bold,Italic,Strikethrough,Code,Link2,Image,List,ListOrdered,ListChecks,TextQuote,SquareCode,Table2,Minus,FoldVertical}
const Icon={props:['name'],render(){return h('svg',{class:'i',viewBox:'0 0 24 24',fill:'none',stroke:'currentColor','stroke-width':1.75,'stroke-linecap':'round','stroke-linejoin':'round'},icons[this.name].map(([t,a])=>h(t,a)))}}
const md=new MarkdownIt({html:false,linkify:false})
md.renderer.rules.image=(tokens,i)=>'〔图片 · '+md.utils.escapeHtml(tokens[i].content)+'〕'
md.renderer.rules.link_open=()=>'<span class="link">'
md.renderer.rules.link_close=()=>'</span>'

const editorExtensions=[
 drawSelection(),
 dropCursor(),
 highlightActiveLine(),
 history(),
 indentOnInput(),
 bracketMatching(),
 syntaxHighlighting(defaultHighlightStyle,{fallback:true}),
 markdown(),
 EditorView.lineWrapping,
 keymap.of([...defaultKeymap,...historyKeymap])
]

function readReloadStamp(){try{return Number(sessionStorage.getItem('panel_reloaded')||0)}catch{return 0}}
function setReloadStamp(){try{sessionStorage.setItem('panel_reloaded',String(Date.now()))}catch{}}
function clearReloadStamp(){try{sessionStorage.removeItem('panel_reloaded')}catch{}}

function initial(){return {parts:null,frontEdit:'',startBody:'',focus:false,split:false,showMeta:false,count:0,rendered:'',tagPublish:false,tagSaving:false,tagText:'',tagError:'',selected:[],showNewTag:false,newGlobalTag:'',inlineTag:'',tagMutating:false,pendingDeleteTag:'',deleteTagError:'',
groups:[['Undo2','Redo2'],['Heading1','Heading2','Heading3'],['Bold','Italic','Strikethrough','Code'],['Link2','Image'],['List','ListOrdered','ListChecks','TextQuote'],['SquareCode','Table2','Minus','FoldVertical']],
labels:{Undo2:'撤销',Redo2:'重做',Heading1:'一级标题',Heading2:'二级标题',Heading3:'三级标题',Bold:'加粗 Ctrl+B',Italic:'斜体 Ctrl+I',Strikethrough:'删除线',Code:'行内代码',Link2:'链接',Image:'图片地址',List:'无序列表',ListOrdered:'有序列表',ListChecks:'任务列表',TextQuote:'引用',SquareCode:'代码块',Table2:'表格',Minus:'分隔线',FoldVertical:'折叠详情'}}}

const tagActions={
 async chooseTags(publish){
  if(this.busy||this.tagMutating||this.$refs.tagsDialog?.open)return
  this.busy=true
  try{
   if(!await this.save(true))return
   if(this.post.BadMeta||!this.parts?.hasFront){this.err='请先修复文章头部属性后再编辑标签';return}
   if(this.$refs.tagsDialog?.open)return
   this.tagPublish=publish;this.tagError='';this.tagText='';this.selected=[...this.post.Tags||[]]
   this.$refs.tagsDialog.showModal();this.$refs.tagBox?.focus()
  }finally{
   this.busy=false
   if(this.dirty()&&!this.conflict)this.scheduleSave()
  }
 },
 flipTag(t){const low=t.toLowerCase();this.selected=this.selected.some(x=>x.toLowerCase()===low)?this.selected.filter(x=>x.toLowerCase()!==low):[...this.selected,t];this.tagText='';this.tagError=''},
 addTag(){
  const next=addTagToList(this.selected,this.tagText,this.tags)
  if(next.length!==this.selected.length)this.selected=next
  this.tagText='';this.tagError=''
 },
 onTagEnter(e,kind){
  if(e.isComposing||e.keyCode===229)return
  e.preventDefault()
  if(kind==='inline')this.quickAddTag()
  else this.addTag()
 },
 toggleSidebarTagInput(){
  this.showNewTag=!this.showNewTag
  this.newGlobalTag=''
  if(this.showNewTag)nextTick(()=>this.$refs.sidebarTagInput?.focus())
 },
 async createGlobalTag(){
  if(this.tagMutating||this.busy)return
  const t=this.newGlobalTag.trim()
  if(!t)return
  this.tagMutating=true
  try{
   const res=await this.api('tags/add',{Tag:t})
   if(!res)return
   this.savedTags=res.tags||[]
   this.newGlobalTag=''
   this.showNewTag=false
   this.status=res.existed?`标签 #${res.tag} 已存在`:`已添加标签 #${res.tag}`
  }finally{this.tagMutating=false}
 },
 askDeleteTag(t){
  if(this.busy||this.tagMutating||this.$refs.deleteTagDialog?.open)return
  this.pendingDeleteTag=t
  this.deleteTagError=''
  this.$refs.deleteTagDialog?.showModal()
 },
 async confirmDeleteTag(){
  if(this.tagMutating||this.busy||!this.pendingDeleteTag)return
  this.tagMutating=true
  this.busy=true
  this.deleteTagError=''
  let reopenPost=null
  let doneMsg=''
  try{
   if(this.post&&!this.conflict&&!await this.save(true)){
    this.deleteTagError=this.err||'请先保存当前文章改动后再删除标签'
    return
   }
   const target=this.pendingDeleteTag
   const res=await this.api('tags/delete',{Tag:target})
   if(!res){this.deleteTagError=this.err||'删除标签失败，请重试';return}
   this.posts=sortPosts(res.posts||[])
   this.savedTags=res.tags||[]
   if(this.activeTag.toLowerCase()===target.toLowerCase())this.activeTag=''
   this.$refs.deleteTagDialog?.close()
   this.pendingDeleteTag=''
   if(this.post&&!this.conflict){
    const updated=this.posts.find(x=>x.File===this.post.File)
    if(updated&&(updated.Text!==this.post.Text||updated.Base!==this.post.Base)){
     reopenPost=updated
    }
   }
   doneMsg=res.updated>0?`已删除标签 #${target}，并更新 ${res.updated} 篇文章`:`已删除标签 #${target}`
  }finally{
   this.busy=false
   this.tagMutating=false
  }
  if(reopenPost)await this.open(reopenPost,true)
  if(doneMsg)this.status=doneMsg
 },
 async quickRemoveTag(t){
  if(this.busy||this.tagMutating||this.conflict||!this.post)return
  this.busy=true
  const prevFront=this.frontEdit
  try{
   if(!await this.save(true))return
   if(this.post.BadMeta||!this.parts?.hasFront){this.err='请先修复文章头部属性后再编辑标签';return}
   const next=removeTagFromList(this.post.Tags||[],t)
   this.frontEdit=withTags(this.frontEdit,next)
   if(!await this.save(true)){this.frontEdit=prevFront;return}
   this.status=`已移除标签 #${t}`
  }catch(e){this.frontEdit=prevFront;this.err=e.message||'移除标签失败'}
  finally{this.busy=false;if(this.dirty()&&!this.conflict)this.scheduleSave()}
 },
 async quickAddTag(){
  if(this.busy||this.tagMutating||this.conflict||!this.post)return
  const raw=this.inlineTag.trim()
  if(!raw)return
  this.busy=true
  const prevFront=this.frontEdit
  try{
   if(!await this.save(true))return
   if(this.post.BadMeta||!this.parts?.hasFront){this.err='请先修复文章头部属性后再编辑标签';return}
   const cur=this.post.Tags||[]
   const next=addTagToList(cur,raw,this.tags)
   if(next.length===cur.length){this.inlineTag='';this.status='该标签已存在';return}
   this.frontEdit=withTags(this.frontEdit,next)
   if(!await this.save(true)){this.frontEdit=prevFront;return}
   this.inlineTag=''
   this.status=`已添加标签 #${next[next.length-1]}`
  }catch(e){this.frontEdit=prevFront;this.err=e.message||'添加标签失败'}
  finally{this.busy=false;if(this.dirty()&&!this.conflict)this.scheduleSave()}
 },
 async applyTags(){
  if(this.tagSaving||this.busy)return
  this.addTag()
  this.tagSaving=true
  const prevFront=this.frontEdit
  try{
   if(JSON.stringify(this.post.Tags||[])!==JSON.stringify(this.selected)){
    this.frontEdit=withTags(this.frontEdit,this.selected)
    if(!await this.save(true)){
     this.frontEdit=prevFront
     throw Error(this.err||'标签暂存失败，请重试。')
    }
   }
   this.$refs.tagsDialog.close()
   if(this.tagPublish)await this.publish()
  }catch(e){this.tagError=e.message}
  finally{this.tagSaving=false}
 }
}

const actions={...tagActions,
 prepare(){this.parts=splitFrontmatter(this.post.Text);this.frontEdit=this.parts.frontEdit;this.startBody=this.parts.bodyStart;this.conflict=!!this.post.Conflict;this.showMeta=this.post.Title==='未命名文章';this.rendered=''},
 scheduleSave(){clearTimeout(timer);timer=setTimeout(()=>this.save(),1700)},
 changed(){this.status='待暂存';if(!this.busy&&!this.conflict)this.scheduleSave();clearTimeout(draw);draw=setTimeout(()=>this.renderBody(),this.split?220:160)},
 toggleSplit(){this.split=!this.split;this.renderBody();nextTick(()=>view?.requestMeasure())},
 renderBody(){if(!view)return;const body=view.state.doc.toString();this.count=body.replace(/\s/g,'').length;if(this.split)this.rendered=renderMarkdown(md,body)},
 tool(name){
  if(!view)return
  if(name==='Undo2'||name==='Redo2'){(name==='Undo2'?undo:redo)(view);view.focus();return}
  const {from,to}=view.state.selection.main
  const change=applyTool(view.state.doc.toString(),from,to,name)
  view.dispatch({changes:{from:change.from,to:change.to,insert:change.insert},selection:{anchor:change.anchor,head:change.head},scrollIntoView:true});view.focus()
 }
}

const app=createApp({
 data:()=>({...initial(),posts:[],savedTags:[],token:'',post:null,status:'',err:'',page:'',tab:'全部文章',q:'',activeTag:'',expanded:false,busy:false,conflict:false,authExpired:false,history:[],mountedAt:0}),
 computed:{
  tags(){return dedupeTags(this.posts,this.savedTags)},
  tagCounts(){return countTags(this.posts)},
  filtered(){return filterPosts(this.posts,this.tab,this.q,this.activeTag)},
  pendingDeleteCount(){return this.pendingDeleteTag?(this.tagCounts[this.pendingDeleteTag.toLowerCase()]||0):0}
 },
 watch:{
  expanded(v){document.body.classList.toggle('drawer-open',!!v)}
 },
 async mounted(){
  this.mountedAt=Date.now()
  const s=await window.panelStatus||await this.api('status')
  delete window.panelStatus
  if(!s?.token){
   if(Date.now()-readReloadStamp()>3000){setReloadStamp();location.reload();return}
   this.err=s?._error||'登录状态无效，请检查 Cookie 与反向代理配置后手动刷新'
   return
  }
  this.token=s.token
  this.savedTags=s.tags||[]
  if(s.posts)this.posts=sortPosts(s.posts)
  else await this.refresh()
  if(!this.authExpired)clearReloadStamp()
  window.addEventListener('keydown',e=>{
   if(e.key==='Escape'&&this.expanded){this.expanded=false;return}
   if(this.$refs.tagsDialog?.open||this.$refs.deleteTagDialog?.open||e.altKey||e.shiftKey)return
   if((e.metaKey||e.ctrlKey)&&this.token){
    const k=e.key.toLowerCase()
    const inEditor=document.querySelector('#editor')?.contains(document.activeElement)
    if(this.post&&!this.page&&inEditor&&['b','i'].includes(k)){e.preventDefault();this.tool(k==='b'?'Bold':'Italic')}
    if(this.post&&k==='s'){e.preventDefault();if(!this.busy&&!this.conflict)this.save()}
    if(k==='k'){e.preventDefault();this.search()}
   }
  })
  window.onbeforeunload=e=>{if(this.dirty()){e.preventDefault();e.returnValue=''}}
 },
 methods:{...actions,
  theme(){localStorage.dark=document.body.classList.toggle('dark')},
  async api(path,body={},rev=''){
   try{
    const r=await fetch('/api/'+path,{method:'POST',headers:{'Content-Type':'application/json','X-CSRF':this.token,'X-Revision':rev},body:JSON.stringify(body)})
    const raw=await r.text()
    let v=null
    try{v=raw?JSON.parse(raw):null}catch{}
    if(!r.ok){
     if(r.status===401&&path!=='login'){
      this.authExpired=true
      if(!this.dirty()&&Date.now()-this.mountedAt>3000&&Date.now()-readReloadStamp()>5000)this.relogin()
     }
     if(r.status===409&&['save','preview','publish'].includes(path)&&v?.error?.includes('内容已变化'))this.conflict=true
     throw Error(v?.error||(r.status>=500?`服务暂时不可用 (HTTP ${r.status})`:`请求失败 (HTTP ${r.status})`))
    }
    if(v===null&&raw)throw Error('服务返回了无效响应')
    this.err='';return v
   }catch(e){this.err=e.message||'请求失败';return null}
  },
  async logout(){
   if(this.busy)return
   if(this.authExpired){window.onbeforeunload=null;clearReloadStamp();location.reload();return}
   if(this.dirty()&&!this.conflict&&!await this.save(true))return
   if(await this.api('logout')||this.authExpired){window.onbeforeunload=null;clearReloadStamp();location.reload()}
  },
  relogin(){clearTimeout(timer);clearTimeout(draw);view?.destroy();view=null;this.post=null;this.page='';this.status='';this.conflict=false;this.authExpired=false;this.token='';window.onbeforeunload=null;setReloadStamp();location.reload()},
  async refresh(){const ps=await this.api('list');if(ps)this.posts=sortPosts(ps)},
  async go(t,q='',tag='',skipSave=false){
   if(this.busy||this.tagMutating)return
   this.busy=true
   try{
    if(!skipSave&&!await this.save(true))return
    clearTimeout(timer);clearTimeout(draw)
    view?.destroy();view=null
    this.post=null;this.focus=false;this.page='';this.status='';this.conflict=false;this.expanded=false;this.tab=t;this.q=q;this.activeTag=tag
    if(t==='构建记录')this.history=await this.api('history')||[]
   }finally{this.busy=false}
  },
  async search(){await this.go('全部文章');await nextTick();document.querySelector('#search')?.focus()},
  async create(){
   if(this.busy||this.tagMutating)return
   this.busy=true
   let created=null
   try{
    if(!await this.save(true))return
    created=await this.api('new')
    if(created)this.posts=sortPosts([created,...this.posts])
   }finally{this.busy=false}
   if(created)await this.open(created,true)
  },
  async open(p,skipSave=false){
   if(this.busy||this.tagMutating)return
   if(!skipSave&&this.post?.File===p.File&&!this.page){this.expanded=false;return}
   this.busy=true
   try{
    if(!skipSave&&!await this.save(true))return
    clearTimeout(timer);clearTimeout(draw)
    view?.destroy();view=null
    const target=this.posts.find(x=>x.File===p.File)||p
    this.page='';this.post=target;this.expanded=false;this.prepare();this.status=this.post.Pending?'已暂存':''
    await nextTick()
    const el=document.querySelector('#editor')
    if(!el||this.post?.File!==target.File)return
    view=new EditorView({doc:this.startBody,parent:el,extensions:[...editorExtensions,EditorView.updateListener.of(u=>{if(u.docChanged)this.changed()})]})
    this.renderBody();window.scrollTo(0,0)
   }finally{this.busy=false}
  },
  body(){return assembleBody(this.parts,this.frontEdit,view.state.doc.toString())},
  dirty(){return !!(view&&this.post&&this.body()!==this.post.Text)},
  update(p){
   this.post=p;this.conflict=!!p.Conflict
   const i=this.posts.findIndex(x=>x.File===p.File)
   if(i>=0)this.posts[i]=p;else this.posts.push(p)
   this.posts=sortPosts(this.posts)
  },
  save(force=false){
   clearTimeout(timer)
   if(!force&&this.busy)return Promise.resolve(false)
   const run=async()=>{
    if(!this.dirty())return true
    const file=this.post.File
    const wasMissingFront=!this.parts?.hasFront
    this.status='暂存中'
    const text=this.body()
    const p=await this.api('save',{...this.post,Text:text},await hash(this.post.Text))
    if(!p){this.status='暂存失败';return false}
    if(this.post?.File!==file)return true
    this.update(p)
    if(wasMissingFront&&!p.BadMeta&&!this.dirty()){
     this.prepare()
     if(view&&view.state.doc.toString()!==this.startBody){
      view.dispatch({changes:{from:0,to:view.state.doc.length,insert:this.startBody}})
      clearTimeout(timer)
     }
    }
    this.status=this.dirty()?'待暂存':p.Pending?'已暂存':''
    return !this.dirty()
   }
   queue=queue.catch(()=>false).then(run).catch(e=>{this.err=e.message||'暂存失败';this.status='暂存失败';return false})
   return queue
  },
  async preview(){
   if(this.page){this.page='';nextTick(()=>view?.requestMeasure());return}
   if(this.busy||this.tagMutating)return
   this.busy=true
   try{
    if(!await this.save(true))return
    const snapFile=this.post.File
    const snapText=this.post.Text
    const h=await this.api('preview',this.post,await hash(this.post.Text))
    if(h&&this.post?.File===snapFile&&this.post?.Text===snapText&&!this.dirty()){
     const parsed=new DOMParser().parseFromString(h,'text/html')
     this.page=sanitizePreviewDoc(parsed)
    }
   }finally{
    this.busy=false
    if(this.dirty()&&!this.conflict)this.scheduleSave()
   }
  },
  async publish(){
   if(this.busy||this.tagMutating)return
   this.busy=true
   try{
    if(!await this.save(true))return
    const file=this.post.File
    this.status='构建中'
    const p=await this.api('publish',this.post,await hash(this.post.Text))
    if(p&&this.post?.File===file)this.update(p)
    this.status=p?(this.dirty()?'待暂存':'测试站已发布'):'发布失败'
   }finally{
    this.busy=false
    if(this.dirty()&&!this.conflict)this.scheduleSave()
   }
  },
  async discard(){
   if(this.busy||this.tagMutating||!this.post)return
   this.busy=true
   let r=null
   const file=this.post.File
   try{
    clearTimeout(timer);clearTimeout(draw)
    r=await this.api('discard',{File:file})
    if(!r)return
    if(r.deleted){
     this.posts=this.posts.filter(x=>x.File!==file)
     view?.destroy();view=null
     this.post=null;this.conflict=false;this.page='';this.status='';this.tab='全部文章'
    }else{
     this.update(r)
    }
   }finally{this.busy=false}
   if(r&&!r.deleted)await this.open(r,true)
  }
 }
})
app.component('icon',Icon);app.mount('#app')
