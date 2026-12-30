import {createApp, nextTick, h} from 'vue/dist/vue.esm-bundler.js'
import {CircleArrowUp,RefreshCw,CircleCheck,CircleAlert,LoaderCircle,GitCommitHorizontal,ArrowRight,Info,Terminal,Files,FilePenLine,History,FileText,Search,Sun,Moon,Calendar,Tag,Hash,Plus,X,Check,Copy,LogOut,ChevronRight,Menu,Ellipsis,Clock,Pencil,Trash2,RotateCcw,ExternalLink,SlidersHorizontal,Columns2,Maximize2,Minimize2,Undo2,Redo2,Heading1,Heading2,Heading3,Bold,Italic,Strikethrough,Code,Link2,Image,List,ListOrdered,ListChecks,TextQuote,SquareCode,Table2,Minus,FoldVertical} from 'lucide'
import {splitFrontmatter,assembleBody,withTags,withTitle,withDraft,withDate,applyTool,renderMarkdown,sortPosts,dedupeTags,countTags,filterPosts,addTagToList,removeTagFromList,parseHistoryEntry} from './editor.js'

let view,timer,draw,copyTimer,themeTimer,splitRaf=0,renderedSrc=null,cmdReturnFocus=null,queue=Promise.resolve()
const hasDraggedFiles=e=>Array.from(e?.dataTransfer?.types||[]).includes('Files')
let cmMod,cmPromise,mdInst,mdPromise
function loadCM(){
 if(cmMod)return Promise.resolve(cmMod)
 return cmPromise ||= import('./cm.js').then(m=>{cmMod=m;return m}).catch(e=>{cmPromise=null;throw e})
}
function loadMD(){
 if(mdInst)return Promise.resolve(mdInst)
 return mdPromise ||= import('./md.js').then(m=>{mdInst=m.createMarkdown();return mdInst}).catch(e=>{mdPromise=null;throw e})
}
function preloadMD(){
 if(mdInst||mdPromise)return
 const run=()=>loadMD().catch(()=>{})
 if(typeof requestIdleCallback==='function')requestIdleCallback(run,{timeout:1500})
 else setTimeout(run,300)
}

async function hash(s){return Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256',new TextEncoder().encode(s))),v=>v.toString(16).padStart(2,'0')).join('')}
const icons={CircleArrowUp,RefreshCw,CircleCheck,CircleAlert,LoaderCircle,GitCommitHorizontal,ArrowRight,Info,Terminal,Files,FilePenLine,History,FileText,Search,Sun,Moon,Calendar,Tag,Hash,Plus,X,Check,Copy,LogOut,ChevronRight,Menu,Ellipsis,Clock,Pencil,Trash2,RotateCcw,ExternalLink,SlidersHorizontal,Columns2,Maximize2,Minimize2,Undo2,Redo2,Heading1,Heading2,Heading3,Bold,Italic,Strikethrough,Code,Link2,Image,List,ListOrdered,ListChecks,TextQuote,SquareCode,Table2,Minus,FoldVertical}
const Icon={props:['name'],render(){return h('svg',{class:'i',viewBox:'0 0 24 24',fill:'none',stroke:'currentColor','stroke-width':1.75,'stroke-linecap':'round','stroke-linejoin':'round'},icons[this.name].map(([t,a])=>h(t,a)))}}

function readReloadStamp(){try{return Number(sessionStorage.getItem('panel_reloaded')||0)}catch{return 0}}
function setReloadStamp(){try{sessionStorage.setItem('panel_reloaded',String(Date.now()))}catch{}}
function clearReloadStamp(){try{sessionStorage.removeItem('panel_reloaded')}catch{}}

function initial(){return {parts:null,frontEdit:'',startBody:'',titleEdit:'',focus:false,split:false,showMeta:false,count:0,rendered:'',tagPublish:false,tagSaving:false,tagText:'',tagError:'',selected:[],showNewTag:false,newGlobalTag:'',inlineTag:'',tagPopOpen:false,manageTags:false,copiedUrl:false,isDark:document.body.classList.contains('dark'),tagMutating:false,pendingDeleteTag:'',deleteTagError:'',pendingRenameTag:'',renameTagText:'',renameTagError:'',deletePostError:'',moreOpen:false,cmdOpen:false,cmdQ:'',cmdIdx:0,uploading:false,dragOver:false,pendingRollback:'',rollbackError:'',
groups:[['Undo2','Redo2'],['Heading1','Heading2','Heading3'],['Bold','Italic','Strikethrough','Code'],['Link2','Image'],['List','ListOrdered','ListChecks','TextQuote'],['SquareCode','Table2','Minus','FoldVertical']],
labels:{Undo2:'撤销',Redo2:'重做',Heading1:'一级标题',Heading2:'二级标题',Heading3:'三级标题',Bold:'加粗 Ctrl+B',Italic:'斜体 Ctrl+I',Strikethrough:'删除线',Code:'行内代码',Link2:'链接',Image:'上传图片',List:'无序列表',ListOrdered:'有序列表',ListChecks:'任务列表',TextQuote:'引用',SquareCode:'代码块',Table2:'表格',Minus:'分隔线',FoldVertical:'折叠详情'}}}

const tagActions={
 async chooseTags(publish){
  if(this.busy||this.tagMutating||this.$refs.tagsDialog?.open)return
  this.closeTagPopover();this.moreOpen=false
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
 isPostTag(t){const low=String(t||'').toLowerCase();return !!(this.post?.Tags||[]).some(x=>x.toLowerCase()===low)},
 toggleTagPopover(){
  if(this.busy||this.tagMutating||this.conflict)return
  this.moreOpen=false
  if(this.tagPopOpen){this.closeTagPopover();return}
  this.tagPopOpen=true
  this.inlineTag=''
  nextTick(()=>this.$refs.inlineTagBox?.focus())
 },
 closeTagPopover(){this.tagPopOpen=false;this.inlineTag=''},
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
  if(this.showNewTag){
   this.manageTags=false
   nextTick(()=>this.$refs.sidebarTagInput?.focus())
  }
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
 askRenameTag(t){
  if(this.busy||this.tagMutating||this.$refs.renameTagDialog?.open)return
  this.pendingRenameTag=t
  this.renameTagText=t
  this.renameTagError=''
  this.$refs.renameTagDialog?.showModal()
  nextTick(()=>{const el=this.$refs.renameTagBox;if(el){el.focus();el.select()}})
 },
 async confirmRenameTag(){
  if(this.tagMutating||this.busy||!this.pendingRenameTag)return
  const oldTag=this.pendingRenameTag
  const newTag=this.renameTagText.trim()
  if(!newTag){this.renameTagError='请输入新标签名';return}
  if(newTag===oldTag){this.$refs.renameTagDialog?.close();this.pendingRenameTag='';return}
  this.tagMutating=true
  this.busy=true
  this.renameTagError=''
  let reopenPost=null
  let doneMsg=''
  try{
   if(this.post&&!this.conflict&&!await this.save(true)){
    this.renameTagError=this.err||'请先保存当前文章改动后再重命名标签'
    return
   }
   const res=await this.api('tags/rename',{Tag:oldTag,NewTag:newTag})
   if(!res){this.renameTagError=this.err||'重命名标签失败，请重试';return}
   this.posts=sortPosts(res.posts||[])
   this.savedTags=res.tags||[]
   if(this.activeTag.toLowerCase()===oldTag.toLowerCase())this.activeTag=res.tag||newTag
   this.$refs.renameTagDialog?.close()
   this.pendingRenameTag=''
   this.renameTagText=''
   if(this.post&&!this.conflict){
    const updated=this.posts.find(x=>x.File===this.post.File)
    if(updated&&(updated.Text!==this.post.Text||updated.Base!==this.post.Base)){
     reopenPost=updated
    }
   }
   doneMsg=res.updated>0?`已重命名 #${oldTag} → #${res.tag||newTag}，更新 ${res.updated} 篇文章`:`已重命名 #${oldTag} → #${res.tag||newTag}`
  }finally{
   this.busy=false
   this.tagMutating=false
  }
  if(reopenPost)await this.open(reopenPost,true)
  if(doneMsg)this.status=doneMsg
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
   if(!this.tags.length)this.manageTags=false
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
 async quickAddTag(rawOverride){
  if(this.busy||this.tagMutating||this.conflict||!this.post)return
  const fromInput=typeof rawOverride!=='string'
  const raw=(fromInput?this.inlineTag:rawOverride).trim()
  if(!raw)return
  this.busy=true
  const prevFront=this.frontEdit
  try{
   if(!await this.save(true))return
   if(this.post.BadMeta||!this.parts?.hasFront){this.err='请先修复文章头部属性后再编辑标签';return}
   const cur=this.post.Tags||[]
   const next=addTagToList(cur,raw,this.tags)
   if(next.length===cur.length){if(fromInput)this.inlineTag='';this.status='该标签已存在';return}
   this.frontEdit=withTags(this.frontEdit,next)
   if(!await this.save(true)){this.frontEdit=prevFront;return}
   if(fromInput)this.inlineTag=''
   this.status=`已添加标签 #${next[next.length-1]}`
  }catch(e){this.frontEdit=prevFront;this.err=e.message||'添加标签失败'}
  finally{this.busy=false;if(this.dirty()&&!this.conflict)this.scheduleSave()}
 },
 async togglePostTag(t){
  if(this.busy||this.tagMutating||this.conflict||!this.post)return
  if(this.isPostTag(t))await this.quickRemoveTag(t)
  else await this.quickAddTag(t)
 },
 async applyTags(){
  if(this.tagSaving||this.busy||this.tagMutating)return
  this.addTag()
  this.tagSaving=true
  const prevFront=this.frontEdit
  try{
   let nextFront=this.frontEdit
   let needSave=false
   if(JSON.stringify(this.post.Tags||[])!==JSON.stringify(this.selected)){
    nextFront=withTags(nextFront,this.selected)
    needSave=true
   }
   if(this.tagPublish&&this.post.Draft){
    nextFront=withDraft(nextFront,false)
    needSave=true
   }
   if(needSave){
    this.frontEdit=nextFront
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
 prepare(){
  this.parts=splitFrontmatter(this.post.Text)
  this.frontEdit=this.parts.frontEdit
  this.startBody=this.parts.bodyStart
  this.titleEdit=this.post.Title||''
  this.conflict=!!this.post.Conflict
  this.showMeta=false
  cancelAnimationFrame(splitRaf);splitRaf=0;renderedSrc=null
  this.rendered=''
  nextTick(()=>this.resizeTitle())
 },
 resizeTitle(){
  const el=this.$refs.titleInput
  if(!el)return
  el.style.height='auto'
  el.style.height=el.scrollHeight+'px'
 },
 onTitleInput(e){
  if(!this.post||this.conflict||!this.parts?.hasFront||this.post.BadMeta)return
  const raw=String(e.target.value||'').replace(/[\r\n]+/g,' ')
  if(e.target.value!==raw)e.target.value=raw
  this.titleEdit=raw
  this.resizeTitle()
  try{
   this.frontEdit=withTitle(this.frontEdit,raw)
   this.changed()
  }catch(err){this.err=err.message||'更新标题失败'}
 },
 onTitleEnter(e){
  if(e.isComposing||e.keyCode===229)return
  e.preventDefault()
  view?.focus()
 },
 async toggleDraft(){
  this.moreOpen=false
  if(this.busy||this.tagMutating||this.conflict||!this.post)return
  if(this.post.BadMeta||!this.parts?.hasFront){this.err='请先修复文章头部属性后再修改状态';return}
  this.busy=true
  const prevFront=this.frontEdit
  try{
   if(!await this.save(true))return
   const nextDraft=!this.post.Draft
   this.frontEdit=withDraft(this.frontEdit,nextDraft)
   if(!await this.save(true)){this.frontEdit=prevFront;return}
   this.status=nextDraft?'已标记为草稿':'已取消草稿标记'
  }catch(e){this.frontEdit=prevFront;this.err=e.message||'更新状态失败'}
  finally{this.busy=false;if(this.dirty()&&!this.conflict)this.scheduleSave()}
 },
 async setTodayDate(){
  if(this.busy||this.tagMutating||this.conflict||!this.post)return
  if(this.post.BadMeta||!this.parts?.hasFront){this.err='请先修复文章头部属性后再修改日期';return}
  this.busy=true
  const prevFront=this.frontEdit
  try{
   if(!await this.save(true))return
   const iso=new Date().toISOString().replace(/\.\d{3}Z$/,'Z')
   this.frontEdit=withDate(this.frontEdit,iso)
   if(!await this.save(true)){this.frontEdit=prevFront;return}
   this.status='已更新日期为当前时间'
  }catch(e){this.frontEdit=prevFront;this.err=e.message||'更新日期失败'}
  finally{this.busy=false;if(this.dirty()&&!this.conflict)this.scheduleSave()}
 },
 askDiscard(){
  this.moreOpen=false
  if(this.busy||this.tagMutating||!this.post)return
  this.$refs.discardDialog?.showModal()
 },
 async confirmDiscard(){
  this.$refs.discardDialog?.close()
  await this.discard()
 },
 askDeletePost(){
  this.moreOpen=false
  if(this.busy||this.tagMutating||!this.post)return
  this.deletePostError=''
  this.$refs.deletePostDialog?.showModal()
 },
 async confirmDeletePost(){
  if(this.busy||this.tagMutating||!this.post)return
  this.busy=true
  this.deletePostError=''
  const file=this.post.File
  try{
   clearTimeout(timer);clearTimeout(draw);clearTimeout(copyTimer)
   if(!this.conflict&&this.dirty()&&!await this.save(true)){
    this.deletePostError=this.err||'请先解决暂存错误后再删除'
    return
   }
   const r=await this.api('delete',{...this.post},await hash(this.post.Text))
   if(!r){this.deletePostError=this.err||'删除失败，请重试';return}
   this.$refs.deletePostDialog?.close()
   this.posts=this.posts.filter(x=>x.File!==file)
   view?.destroy();view=null
   cancelAnimationFrame(splitRaf);splitRaf=0;renderedSrc=null;this.rendered=''
   this.post=null;this.focus=false;this.conflict=false;this.tagPopOpen=false;this.inlineTag='';this.copiedUrl=false;this.moreOpen=false;this.tab='全部文章'
   this.status='文章已删除'
  }finally{this.busy=false}
 },
 scheduleSave(){clearTimeout(timer);timer=setTimeout(()=>this.save(),1700)},
 changed(){this.status='待暂存';if(!this.busy&&!this.conflict)this.scheduleSave();clearTimeout(draw);draw=setTimeout(()=>this.renderBody(),this.split?220:160)},
 preloadSplit(){loadMD().catch(()=>{})},
 toggleSplit(){
  this.split=!this.split
  cancelAnimationFrame(splitRaf);splitRaf=0
  if(this.split&&view&&view.state.doc.toString()!==renderedSrc){
   // 把 Markdown 解析和 DOM 注入移到下一帧，避免与宽屏重排、编辑器折行重测挤在同一帧。
   splitRaf=requestAnimationFrame(()=>{splitRaf=0;this.renderSplit()})
  }
  nextTick(()=>{this.resizeTitle();view?.requestMeasure()})
 },
 renderBody(){
  if(!view)return
  const body=view.state.doc.toString()
  this.count=body.replace(/\s/g,'').length
  if(this.split)this.renderSplit()
 },
 renderSplit(){
  if(!this.split||!view)return
  const body=view.state.doc.toString()
  if(body===renderedSrc)return
  if(mdInst){
   this.rendered=renderMarkdown(mdInst,body)
   renderedSrc=body
   return
  }
  const file=this.post?.File
  loadMD().then(m=>{
   if(!this.split||!view||this.post?.File!==file)return
   const cur=view.state.doc.toString()
   if(cur===renderedSrc)return
   this.rendered=renderMarkdown(m,cur)
   renderedSrc=cur
  }).catch(()=>{this.err='分栏预览加载失败，请重试'})
 },
 tool(name){
  if(!view)return
  if(name==='Undo2'||name==='Redo2'){const fn=name==='Undo2'?cmMod?.undo:cmMod?.redo;if(fn)fn(view);view.focus();return}
  if(name==='Image'){this.$refs.imgInput?.click();return}
  const {from,to}=view.state.selection.main
  const change=applyTool(view.state.doc.toString(),from,to,name)
  view.dispatch({changes:{from:change.from,to:change.to,insert:change.insert},selection:{anchor:change.anchor,head:change.head},scrollIntoView:true});view.focus()
 },
 async uploadImage(file){
  if(!file||!view||!this.post||this.conflict||this.uploading)return
  if(!/^image\/(png|jpe?g|gif|webp)$/i.test(file.type||'')){
   this.err='仅支持 PNG、JPEG、GIF、WebP 图片'
   return
  }
  if(file.size>10*1024*1024){
   this.err='图片大小不能超过 10 MiB'
   return
  }
  const targetFile=this.post.File
  this.uploading=true
  this.status='上传图片中…'
  try{
   const fd=new FormData()
   fd.append('file',file,file.name||'image.png')
   const r=await fetch('/api/upload',{method:'POST',headers:{'X-CSRF':this.token},body:fd})
   const raw=await r.text()
   let v=null
   try{v=raw?JSON.parse(raw):null}catch{}
   if(!r.ok){
    if(r.status===401)this.authExpired=true
    throw Error(v?.error||`上传失败 (HTTP ${r.status})`)
   }
   if(!v?.url)throw Error('上传返回了无效结果')
   if(!view||this.post?.File!==targetFile)return
   const md=`![${v.alt||'图片'}](${v.url})`
   const {from,to}=view.state.selection.main
   view.dispatch({changes:{from,to,insert:md},selection:{anchor:from+md.length},scrollIntoView:true})
   this.changed()
   this.status='已插入图片'
   this.err=''
  }catch(e){
   this.err=e.message||'上传图片失败'
   this.status='上传失败'
  }finally{this.uploading=false}
 },
 onImagePicked(e){
  const file=e.target?.files?.[0]
  if(e.target)e.target.value=''
  if(file)this.uploadImage(file)
 },
 onEditorPaste(e){
  const items=e.clipboardData?.items
  // 仅在正文编辑器内粘贴图片时上传，标题框等其它输入框保持原生粘贴行为。
  if(!items||this.conflict||!e.target?.closest?.('#editor'))return
  for(const item of items){
   if(item.kind==='file'&&/^image\/(png|jpe?g|gif|webp)$/i.test(item.type)){
    e.preventDefault()
    const file=item.getAsFile()
    if(file)this.uploadImage(file)
    return
   }
  }
 },
 onEditorDragOver(e){
  // 只拦截来自系统的文件拖拽；编辑器内部的文本拖拽交给 CodeMirror 原生处理。
  if(this.conflict||!hasDraggedFiles(e))return
  e.preventDefault()
  if(e.dataTransfer)e.dataTransfer.dropEffect='copy'
  if(!this.dragOver)this.dragOver=true
 },
 onEditorDragLeave(e){
  if(!this.dragOver)return
  const next=e.relatedTarget
  if(next&&e.currentTarget?.contains?.(next))return
  this.dragOver=false
 },
 onEditorDrop(e){
  this.dragOver=false
  if(this.conflict||!hasDraggedFiles(e))return
  e.preventDefault()
  const file=e.dataTransfer?.files?.[0]
  if(file&&/^image\//i.test(file.type||''))this.uploadImage(file)
  else if(file)this.err='仅支持 PNG、JPEG、GIF、WebP 图片'
 },
 openCmd(){
  if(this.busy||this.tagMutating)return
  const active=document.activeElement
  cmdReturnFocus=active&&active!==document.body?active:null
  this.moreOpen=false;this.closeTagPopover();this.expanded=false
  this.cmdQ='';this.cmdIdx=0;this.cmdOpen=true
  nextTick(()=>this.$refs.cmdInput?.focus())
 },
 closeCmd(restore=false){
  if(!this.cmdOpen)return
  this.cmdOpen=false;this.cmdQ='';this.cmdIdx=0
  const el=cmdReturnFocus
  cmdReturnFocus=null
  if(restore===true&&el?.isConnected)nextTick(()=>{if(!this.cmdOpen&&el.isConnected)el.focus({preventScroll:true})})
 },
 onCmdKey(e){
  if(e.isComposing||e.keyCode===229)return
  const len=this.cmdItems.length
  if(e.key==='Escape'){e.preventDefault();this.closeCmd(true);return}
  if(e.key==='ArrowDown'&&len){e.preventDefault();this.cmdIdx=(this.cmdIdx+1)%len;return}
  if(e.key==='ArrowUp'&&len){e.preventDefault();this.cmdIdx=(this.cmdIdx-1+len)%len;return}
  if(e.key==='Enter'&&len){e.preventDefault();this.runCmdItem(this.cmdItems[this.cmdIdx]||this.cmdItems[0])}
 },
 runCmdItem(item){
  if(!item)return
  this.closeCmd()
  if(item.kind==='post')this.open(item.post)
  else if(item.kind==='tag')this.go('全部文章','',item.tag)
  else if(item.action==='new')this.create()
  else if(item.action==='theme')this.theme()
  else if(item.action==='drafts')this.go('草稿箱')
  else if(item.action==='history')this.go('构建记录')
  else if(item.action==='split')this.toggleSplit()
  else if(item.action==='focus')this.focus=!this.focus
  else if(item.action==='update')this.openUpdate()
 },
 askRollback(rel){
  if(this.busy||this.tagMutating||!rel||rel.current)return
  this.pendingRollback=rel.name
  this.rollbackError=''
  this.$refs.rollbackDialog?.showModal()
 },
 async confirmRollback(){
  if(this.busy||this.tagMutating||!this.pendingRollback)return
  this.busy=true
  this.rollbackError=''
  const target=this.pendingRollback
  try{
   const res=await this.api('rollback',{Release:target})
   if(!res){this.rollbackError=this.err||'回滚失败，请重试';return}
   this.releases=res.releases||[]
   if(res.history)this.history=res.history
   this.$refs.rollbackDialog?.close()
   this.pendingRollback=''
   this.status=`已回滚至 ${target}`
  }finally{this.busy=false}
 }
}

// ---- 在线更新 ----
// 面板只负责查询版本和写入更新请求；真正的拉取镜像、重启由宿主机上的更新助手完成。
let updTimer=0,updDeadline=0,updReloadTimer=0,updBootTimer=0,updCopyTimer=0
const UPD_ACTIVE=['queued','pulling','starting']
const UPD_STEP={queued:0,pulling:1,starting:2,success:3}
async function updFetch(token,path,body={},ms=10000){
 const ctl=new AbortController()
 const t=setTimeout(()=>ctl.abort(),ms)
 try{
  const r=await fetch('/api/update/'+path,{method:'POST',cache:'no-store',headers:{'Content-Type':'application/json','X-CSRF':token},body:JSON.stringify(body),signal:ctl.signal})
  let v=null
  try{v=await r.json()}catch{}
  return {ok:r.ok&&!!v,status:r.status,data:v,error:v?.error||(r.ok?'服务返回了无效响应':r.status>=500?`服务暂时不可用 (HTTP ${r.status})`:`请求失败 (HTTP ${r.status})`)}
 }catch{
  return {ok:false,status:0,data:null,error:'网络连接中断'}
 }finally{clearTimeout(t)}
}
async function writeClipboard(text){
 try{if(navigator.clipboard?.writeText){await navigator.clipboard.writeText(text);return true}}catch{}
 try{
  const ta=document.createElement('textarea')
  ta.value=text;ta.setAttribute('readonly','');ta.style.cssText='position:fixed;opacity:0;pointer-events:none'
  document.body.appendChild(ta);ta.select()
  const ok=document.execCommand('copy');ta.remove();return ok
 }catch{return false}
}
function relTime(v){
 const t=typeof v==='number'?v*1000:Date.parse(v||'')
 if(!t)return ''
 const s=Math.max(0,(Date.now()-t)/1000)
 if(s<60)return '刚刚'
 if(s<3600)return `${Math.floor(s/60)} 分钟前`
 if(s<86400)return `${Math.floor(s/3600)} 小时前`
 if(s<86400*30)return `${Math.floor(s/86400)} 天前`
 const d=new Date(t);return `${d.getFullYear()}-${String(d.getMonth()+1).padStart(2,'0')}-${String(d.getDate()).padStart(2,'0')}`
}

const updateActions={
 relTime,
 async updInit(){
  const r=await updFetch(this.token,'status',{},6000)
  if(!r.ok)return
  this.upd={...r.data}
  this.updAdoptTask(r.data.task)
  if(r.data.enabled&&!r.data.dev&&this.updPhase!=='running'){
   clearTimeout(updBootTimer)
   updBootTimer=setTimeout(()=>{if(!this.updChecking&&!this.upd?.state)this.checkUpdate(false)},4000)
  }
 },
 // 页面刷新后接上正在进行的更新，或提示尚未被处理的请求。
 updAdoptTask(t){
  if(!t||this.updPhase)return
  if(t.state==='queued'&&t.stale){this.updPhase='stale';this.updTarget=t.target||'';this.updId=t.id||'';return}
  if(UPD_ACTIVE.includes(t.state)&&!t.stale&&t.target)this.updBegin(t.target,t.id,t.state)
 },
 openUpdate(){
  this.closeCmd();this.expanded=false;this.moreOpen=false;this.closeTagPopover()
  const d=this.$refs.updateDialog
  if(!d||d.open)return
  this.updErr=''
  d.showModal()
  if(!this.updPhase&&!this.updChecking)this.checkUpdate(false)
 },
 closeUpdate(){this.$refs.updateDialog?.open&&this.$refs.updateDialog.close()},
 async checkUpdate(force=false){
  if(this.updChecking||this.updPhase==='running')return
  clearTimeout(updBootTimer)
  this.updChecking=true;this.updCheckErr=''
  try{
   const r=await updFetch(this.token,'check',{Force:!!force},20000)
   if(!r.ok){this.updCheckErr=r.error;return}
   this.upd={...r.data}
   this.updAdoptTask(r.data.task)
  }finally{this.updChecking=false}
 },
 async startUpdate(){
  const target=this.upd?.latest?.sha
  if(this.updStarting||this.updPhase||!target||!this.upd?.agent)return
  this.updStarting=true;this.updErr=''
  try{
   if(this.dirty()&&!this.conflict&&!await this.save(true)){this.updErr='当前文章有未暂存的修改，暂存成功后再更新';return}
   const r=await updFetch(this.token,'start',{Target:target},10000)
   if(!r.ok){
    this.updErr=r.error||'提交更新失败'
    if(r.status===409&&String(r.error).includes('过期')){this.updStarting=false;await this.checkUpdate(true)}
    return
   }
   this.upd={...this.upd,...r.data}
   this.updBegin(target,r.data.id,'queued')
  }finally{this.updStarting=false}
 },
 updBegin(target,id,state){
  this.updTarget=target;this.updId=id||'';this.updPhase='running';this.updMsg='';this.updRolled=false;this.updRestarting=false
  this.updStep=UPD_STEP[state]??0
  updDeadline=Date.now()+6*60*1000
  this.updSchedule(1200)
 },
 updSchedule(ms){clearTimeout(updTimer);updTimer=setTimeout(()=>this.updPoll(),ms)},
 async updPoll(){
  updTimer=0
  if(this.updPhase!=='running')return
  if(Date.now()>updDeadline){this.updPhase='timeout';return}
  const r=await updFetch(this.token,'status',{},4000)
  if(this.updPhase!=='running')return
  if(!r.ok){
   if(r.status===401){this.updPhase='failed';this.updMsg='登录状态已失效，请刷新页面后查看更新结果';return}
   // 容器重启期间连接会断开或由反向代理返回 502/503，属于正常现象。
   if(r.status===0||r.status>=502){this.updRestarting=true;this.updStep=Math.max(this.updStep,2);this.updSchedule(2000);return}
   this.updSchedule(3000);return
  }
  const s=r.data
  this.upd={...this.upd,...s}
  if(s.current===this.updTarget){this.updDone();return}
  const t=s.task
  if(t&&(!this.updId||!t.id||t.id===this.updId)){
   if(t.state==='failed'||t.state==='rolledback'){this.updPhase='failed';this.updRolled=t.state==='rolledback';this.updMsg=t.message||'';return}
   if(t.state==='success'){this.updDone();return}
   if(t.state==='queued'&&t.stale){this.updPhase='stale';return}
   this.updStep=Math.max(this.updStep,UPD_STEP[t.state]??0)
  }
  this.updRestarting=false
  this.updSchedule(1500)
 },
 updDone(){
  clearTimeout(updTimer);updTimer=0
  this.updPhase='success';this.updStep=3;this.updRestarting=false
  this.upd={...this.upd,state:'uptodate'}
  clearTimeout(updReloadTimer)
  if(!this.dirty())updReloadTimer=setTimeout(()=>{if(!this.dirty())location.reload()},1800)
 },
 async cancelUpdate(){
  if(this.updStarting)return
  this.updStarting=true;this.updErr=''
  try{
   const r=await updFetch(this.token,'cancel',{},8000)
   if(!r.ok){
    if(r.status===409&&this.updTarget){this.updBegin(this.updTarget,this.updId,'pulling');return}
    this.updErr=r.error;return
   }
   this.upd={...this.upd,...r.data}
   this.updPhase='';this.updTarget='';this.updId=''
  }finally{this.updStarting=false}
 },
 updReset(){
  clearTimeout(updTimer);updTimer=0
  this.updPhase='';this.updMsg='';this.updErr='';this.updRolled=false
  this.checkUpdate(true)
 },
 reloadNow(){clearTimeout(updReloadTimer);location.reload()},
 async copyUpdCmd(text){
  if(!await writeClipboard(text)){this.updErr='复制失败，请手动选择命令复制';return}
  this.updCopied=text
  clearTimeout(updCopyTimer)
  updCopyTimer=setTimeout(()=>{this.updCopied=''},1600)
 }
}

const app=createApp({
 data:()=>({...initial(),posts:[],savedTags:[],token:'',publicURL:'',post:null,status:'',err:'',tab:'全部文章',q:'',activeTag:'',expanded:false,busy:false,conflict:false,authExpired:false,history:[],releases:[],mountedAt:0,upd:null,updChecking:false,updCheckErr:'',updPhase:'',updStep:0,updTarget:'',updId:'',updMsg:'',updErr:'',updRolled:false,updRestarting:false,updStarting:false,updCopied:''}),
 computed:{
  tags(){return dedupeTags(this.posts,this.savedTags)},
  tagCounts(){return countTags(this.posts)},
  draftCount(){return this.posts.filter(p=>p.Pending||p.Draft).length},
  readMins(){return this.count?Math.max(1,Math.ceil(this.count/350)):0},
  livePostURL(){return (this.publicURL&&this.post&&!this.post.Draft&&!this.post.Pending&&this.post.URL)?this.publicURL+this.post.URL:''},
  popoverTags(){const q=this.inlineTag.trim().toLowerCase();return q?this.tags.filter(t=>t.toLowerCase().includes(q)):this.tags},
  canCreateInlineTag(){const q=this.inlineTag.trim();return !!q&&!this.tags.some(t=>t.toLowerCase()===q.toLowerCase())},
  historyItems(){return (this.history||[]).map(parseHistoryEntry)},
  filtered(){return filterPosts(this.posts,this.tab,this.q,this.activeTag)},
  updView(){
   if(this.updPhase)return this.updPhase
   const u=this.upd
   if(this.updChecking&&!u?.state)return 'loading'
   if(!u)return this.updCheckErr?'error':'loading'
   if(!u.enabled)return 'disabled'
   if(u.dev)return 'dev'
   if(this.updCheckErr&&!u.state)return 'error'
   if(!u.state||u.state==='unknown')return u.error?'error':'loading'
   return u.state
  },
  updInstallCmd(){
   const repo=this.upd?.repo||'shannoncheu/HugoPanel'
   return `curl -fsSL https://raw.githubusercontent.com/${repo}/main/updater/install.sh -o hugopanel-update.sh\nsudo bash hugopanel-update.sh /opt/hugopanel`
  },
  updBadge(){
   if(this.updPhase==='running')return 'busy'
   if(this.updPhase==='success')return 'done'
   if(this.updPhase==='failed'||this.updPhase==='timeout'||this.updPhase==='stale')return 'err'
   return this.upd?.state==='available'?'new':''
  },
  pendingDeleteCount(){return this.pendingDeleteTag?(this.tagCounts[this.pendingDeleteTag.toLowerCase()]||0):0},
  cmdItems(){
   const q=this.cmdQ.trim().toLowerCase()
   const out=[]
   const acts=[
    {id:'a:new',kind:'act',action:'new',icon:'Plus',title:'新建文章',hint:'创建草稿'},
    {id:'a:drafts',kind:'act',action:'drafts',icon:'FilePenLine',title:'前往草稿箱',hint:`${this.draftCount} 篇`},
    {id:'a:history',kind:'act',action:'history',icon:'History',title:'查看构建记录与版本',hint:'回滚'},
    {id:'a:update',kind:'act',action:'update',icon:'CircleArrowUp',title:'检查面板更新',hint:this.upd?.state==='available'?'有新版本':'版本'},
    {id:'a:theme',kind:'act',action:'theme',icon:this.isDark?'Sun':'Moon',title:this.isDark?'切换到浅色模式':'切换到深色模式',hint:'外观'}
   ]
   if(this.post){
    acts.push({id:'a:split',kind:'act',action:'split',icon:'Columns2',title:this.split?'关闭分栏预览':'开启分栏预览',hint:'编辑'})
    acts.push({id:'a:focus',kind:'act',action:'focus',icon:this.focus?'Minimize2':'Maximize2',title:this.focus?'退出专注模式':'进入专注模式',hint:'编辑'})
   }
   for(const p of this.posts){
    if(!q||(p.Title||'').toLowerCase().includes(q)||(p.File||'').toLowerCase().includes(q)||(p.URL||'').toLowerCase().includes(q)||(p.Tags||[]).some(t=>t.toLowerCase().includes(q))){
     out.push({id:'p:'+p.File,kind:'post',post:p,icon:'FileText',title:p.Title,hint:p.Pending?'已暂存':p.Draft?'草稿':p.URL})
     if(out.length>=8)break
    }
   }
   for(const t of this.tags){
    if(!q||t.toLowerCase().includes(q)){
     out.push({id:'t:'+t,kind:'tag',tag:t,icon:'Hash',title:'#'+t,hint:this.tagCounts[t.toLowerCase()]?`${this.tagCounts[t.toLowerCase()]} 篇`:'标签'})
     if(out.length>=14)break
    }
   }
   for(const a of acts){
    if(!q||a.title.toLowerCase().includes(q)||a.hint.toLowerCase().includes(q))out.push(a)
   }
   return out.slice(0,16)
  }
 },
 watch:{
  expanded(v){document.body.classList.toggle('drawer-open',!!v)},
  cmdQ(){this.cmdIdx=0}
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
  this.publicURL=s.publicURL||''
  this.savedTags=s.tags||[]
  if(s.posts)this.posts=sortPosts(s.posts)
  else await this.refresh()
  if(!this.authExpired)clearReloadStamp()
  document.addEventListener('pointerdown',e=>{
   if(this.tagPopOpen&&!this.$refs.tagPopWrap?.contains(e.target))this.closeTagPopover()
   if(this.moreOpen&&!this.$refs.moreWrap?.contains(e.target))this.moreOpen=false
  })
  // 文件误拖到编辑区以外时，阻止浏览器直接打开该文件而丢失未暂存内容。
  window.addEventListener('dragover',e=>{if(hasDraggedFiles(e)&&!e.defaultPrevented)e.preventDefault()})
  window.addEventListener('drop',e=>{if(hasDraggedFiles(e)){e.preventDefault();this.dragOver=false}})
  window.addEventListener('keydown',e=>{
   if(this.cmdOpen){
    if(e.isComposing||e.keyCode===229)return
    if(e.key==='Escape'){e.preventDefault();this.closeCmd(true);return}
    if((e.metaKey||e.ctrlKey)&&!e.altKey&&!e.shiftKey&&e.key.toLowerCase()==='k'){e.preventDefault();this.closeCmd(true)}
    return
   }
   if(e.key==='Escape'&&this.moreOpen){this.moreOpen=false;return}
   if(e.key==='Escape'&&this.tagPopOpen){this.closeTagPopover();return}
   if(e.key==='Escape'&&this.expanded){this.expanded=false;return}
   if(this.$refs.tagsDialog?.open||this.$refs.deleteTagDialog?.open||this.$refs.renameTagDialog?.open||this.$refs.deletePostDialog?.open||this.$refs.discardDialog?.open||this.$refs.rollbackDialog?.open||this.$refs.updateDialog?.open||e.altKey||e.shiftKey)return
   if((e.metaKey||e.ctrlKey)&&this.token){
    const k=e.key.toLowerCase()
    const inEditor=document.querySelector('#editor')?.contains(document.activeElement)
    if(this.post&&inEditor&&['b','i'].includes(k)){e.preventDefault();this.tool(k==='b'?'Bold':'Italic')}
    if(this.post&&k==='s'){e.preventDefault();if(!this.busy&&!this.conflict)this.save()}
    if(k==='k'){e.preventDefault();this.openCmd()}
   }
  })
  window.onbeforeunload=e=>{if(this.dirty()){e.preventDefault();e.returnValue=''}}
  if(!this.authExpired)this.updInit()
 },
 methods:{...actions,...updateActions,
  postStatus(p){if(p?.Pending)return {label:'已暂存',cls:'warn'};if(p?.Draft)return {label:'草稿',cls:'draft'};return {label:'已发布',cls:'ok'}},
  async copyURL(url){
   if(!url)return
   const ok=await writeClipboard(url)
   if(!ok){this.err='复制失败，请手动复制短链';return}
   this.copiedUrl=true
   clearTimeout(copyTimer)
   copyTimer=setTimeout(()=>{this.copiedUrl=false},1600)
  },
  theme(){
   const b=document.body
   if(!window.matchMedia?.('(prefers-reduced-motion: reduce)').matches){
    b.classList.add('theme-anim')
    clearTimeout(themeTimer)
    themeTimer=setTimeout(()=>b.classList.remove('theme-anim'),320)
   }
   this.isDark=b.classList.toggle('dark');localStorage.dark=this.isDark
  },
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
     if(r.status===409&&['save','publish','delete'].includes(path)&&v?.error?.includes('内容已变化'))this.conflict=true
     throw Error(v?.error||(r.status>=500?`服务暂时不可用 (HTTP ${r.status})`:`请求失败 (HTTP ${r.status})`))
    }
    if(v===null&&raw)throw Error('服务返回了无效响应')
    this.err='';return v
   }catch(e){this.err=e.message||'请求失败';return null}
  },
  async logout(){
   if(this.busy||this.tagMutating)return
   this.moreOpen=false;this.cmdOpen=false
   if(this.authExpired){window.onbeforeunload=null;clearReloadStamp();location.reload();return}
   if(this.dirty()&&!this.conflict&&!await this.save(true))return
   if(await this.api('logout')||this.authExpired){window.onbeforeunload=null;clearReloadStamp();location.reload()}
  },
  relogin(){clearTimeout(timer);clearTimeout(draw);clearTimeout(copyTimer);cancelAnimationFrame(splitRaf);splitRaf=0;renderedSrc=null;this.rendered='';this.tagPopOpen=false;this.moreOpen=false;this.cmdOpen=false;this.inlineTag='';this.copiedUrl=false;view?.destroy();view=null;this.post=null;this.status='';this.conflict=false;this.authExpired=false;this.token='';window.onbeforeunload=null;setReloadStamp();location.reload()},
  async refresh(){const ps=await this.api('list');if(ps)this.posts=sortPosts(ps)},
  async go(t,q='',tag='',skipSave=false){
   if(this.busy||this.tagMutating)return
   this.busy=true
   try{
    if(!skipSave&&!await this.save(true))return
    clearTimeout(timer);clearTimeout(draw);clearTimeout(copyTimer)
    view?.destroy();view=null
    cancelAnimationFrame(splitRaf);splitRaf=0;renderedSrc=null;this.rendered=''
    this.post=null;this.focus=false;this.status='';this.conflict=false;this.expanded=false;this.tagPopOpen=false;this.moreOpen=false;this.cmdOpen=false;this.inlineTag='';this.copiedUrl=false;this.tab=t;this.q=q;this.activeTag=tag
    if(t==='构建记录'){
     const [hist,rels]=await Promise.all([this.api('history'),this.api('releases')])
     this.history=hist||[]
     this.releases=rels||[]
    }
   }finally{this.busy=false}
  },
  search(){this.openCmd()},
  async create(){
   if(this.busy||this.tagMutating)return
   this.tagPopOpen=false;this.moreOpen=false;this.cmdOpen=false;this.inlineTag='';this.copiedUrl=false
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
   if(!skipSave&&this.post?.File===p.File){this.expanded=false;this.moreOpen=false;return}
   this.busy=true
   try{
    if(!skipSave&&!await this.save(true))return
    const cm=await loadCM()
    clearTimeout(timer);clearTimeout(draw);clearTimeout(copyTimer)
    view?.destroy();view=null
    const target=this.posts.find(x=>x.File===p.File)||p
    this.post=target;this.expanded=false;this.tagPopOpen=false;this.moreOpen=false;this.cmdOpen=false;this.inlineTag='';this.copiedUrl=false;this.prepare();this.status=this.post.Pending?'已暂存':''
    await nextTick()
    const el=document.querySelector('#editor')
    if(!el||this.post?.File!==target.File)return
    view=cm.createEditor(this.startBody,el,()=>this.changed())
    this.renderBody();if(!this.split)preloadMD();window.scrollTo(0,0)
   }catch{
    this.err='编辑器加载失败，请刷新重试'
   }finally{this.busy=false}
  },
  body(){return assembleBody(this.parts,this.frontEdit,view.state.doc.toString())},
  dirty(){return !!(view&&this.post&&this.body()!==this.post.Text)},
  update(p){
   this.post=p;this.conflict=!!p.Conflict
   const i=this.posts.findIndex(x=>x.File===p.File)
   if(i>=0){
    const prev=this.posts[i]
    const sameMeta=prev.RawDate===p.RawDate&&prev.Date===p.Date&&prev.Title===p.Title&&prev.Pending===p.Pending&&prev.Draft===p.Draft&&prev.URL===p.URL&&JSON.stringify(prev.Tags||[])===JSON.stringify(p.Tags||[])
    this.posts[i]=p
    if(!sameMeta)this.posts=sortPosts(this.posts)
   }else{
    this.posts.push(p)
    this.posts=sortPosts(this.posts)
   }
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
    if(!this.dirty()){
     const nextParts=splitFrontmatter(p.Text)
     if((wasMissingFront&&!p.BadMeta)||this.parts?.hasFront!==nextParts.hasFront){
      this.prepare()
      if(view&&view.state.doc.toString()!==this.startBody){
       view.dispatch({changes:{from:0,to:view.state.doc.length,insert:this.startBody}})
       clearTimeout(timer)
      }
     }else if(nextParts.frontEdit===this.frontEdit&&view&&view.state.doc.toString()===nextParts.bodyStart){
      this.parts=nextParts
     }
     if(document.activeElement!==this.$refs.titleInput&&this.titleEdit!==p.Title){
      this.titleEdit=p.Title||''
      nextTick(()=>this.resizeTitle())
     }
    }
    this.status=this.dirty()?'待暂存':p.Pending?'已暂存':''
    return !this.dirty()
   }
   queue=queue.catch(()=>false).then(run).catch(e=>{this.err=e.message||'暂存失败';this.status='暂存失败';return false})
   return queue
  },
  async publish(){
   this.tagPopOpen=false;this.moreOpen=false;this.inlineTag='';this.copiedUrl=false
   if(this.busy||this.tagMutating)return
   this.busy=true
   try{
    if(!await this.save(true))return
    const file=this.post.File
    this.status='构建中'
    const p=await this.api('publish',this.post,await hash(this.post.Text))
    if(p&&this.post?.File===file)this.update(p)
    this.status=p?(this.dirty()?'待暂存':'已发布'):'发布失败'
   }finally{
    this.busy=false
    if(this.dirty()&&!this.conflict)this.scheduleSave()
   }
  },
  async discard(){
   if(this.busy||this.tagMutating||!this.post)return
   this.tagPopOpen=false;this.moreOpen=false;this.inlineTag='';this.copiedUrl=false
   this.busy=true
   let r=null
   const file=this.post.File
   try{
    clearTimeout(timer);clearTimeout(draw);clearTimeout(copyTimer)
    r=await this.api('discard',{File:file})
    if(!r)return
    if(r.deleted){
     this.posts=this.posts.filter(x=>x.File!==file)
     view?.destroy();view=null
     cancelAnimationFrame(splitRaf);splitRaf=0;renderedSrc=null;this.rendered=''
     this.post=null;this.conflict=false;this.status='';this.tab='全部文章'
    }else{
     this.update(r)
    }
   }finally{this.busy=false}
   if(r&&!r.deleted)await this.open(r,true)
  }
 }
})
app.component('icon',Icon);app.mount('#app')
