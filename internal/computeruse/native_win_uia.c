//go:build windows && cgo

#define WIN32_LEAN_AND_MEAN
#define COBJMACROS
#include <windows.h>
#include <ole2.h>
#include <uiautomationclient.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "native_win.h"

static const CLSID cu_clsid={0xff48dba4,0x60ef,0x4201,{0xaa,0x87,0x54,0x10,0x3e,0xef,0x59,0x4e}};

static void cu_err(char *out,size_t cap,const char *s){if(cap){strncpy(out,s,cap-1);out[cap-1]=0;}}
static void cu_wide_copy(char *out,size_t cap,BSTR value,UINT chars,int *truncated){
    if(!cap)return;out[0]=0;
    if(value){size_t in=0,used=0;
        while(in<chars){WCHAR pair[2]={value[in],0};int units=1;if(value[in]>=0xd800&&value[in]<=0xdbff&&in+1<chars&&value[in+1]>=0xdc00&&value[in+1]<=0xdfff){pair[1]=value[in+1];units=2;}
            char encoded[4];int bytes=WideCharToMultiByte(CP_UTF8,0,pair,units,encoded,sizeof(encoded),NULL,NULL);if(bytes<=0){encoded[0]='?';bytes=1;}
            if(used+(size_t)bytes>=cap){if(truncated)*truncated=1;break;}memcpy(out+used,encoded,(size_t)bytes);used+=(size_t)bytes;in+=(size_t)units;
        }
        if(in<chars&&truncated)*truncated=1;out[used]=0;
    }
}
static void cu_wide(char *out,size_t cap,BSTR value,int *truncated){if(value){cu_wide_copy(out,cap,value,SysStringLen(value),truncated);SysFreeString(value);}else if(cap)out[0]=0;}
static int cu_rect(RECT r,int *x,int *y,int *w,int *h){*x=r.left;*y=r.top;*w=r.right-r.left;*h=r.bottom-r.top;return 1;}
/* computer_use's own role vocabulary (control view), shared with the macOS
 * names; the browser accessibility read asks for browser semantics instead. */
static const char *cu_legacy_role(int t){
    switch(t){
    case UIA_ButtonControlTypeId:return"button"; case UIA_EditControlTypeId:return"edit";
    case UIA_TextControlTypeId:return"text"; case UIA_CheckBoxControlTypeId:return"checkbox";
    case UIA_RadioButtonControlTypeId:return"radio"; case UIA_ComboBoxControlTypeId:return"combobox";
    case UIA_ListControlTypeId:return"list"; case UIA_ListItemControlTypeId:return"listitem";
    case UIA_MenuControlTypeId:return"menu"; case UIA_MenuItemControlTypeId:return"menuitem";
    case UIA_TabControlTypeId:return"tab"; case UIA_TabItemControlTypeId:return"tabitem";
    case UIA_StatusBarControlTypeId:return"statusbar";
    case UIA_WindowControlTypeId:return"window"; case UIA_DocumentControlTypeId:return"document";
    case UIA_PaneControlTypeId:return"pane"; case UIA_TreeControlTypeId:return"tree";
    case UIA_TreeItemControlTypeId:return"treeitem"; case UIA_SliderControlTypeId:return"slider";
    case UIA_ProgressBarControlTypeId:return"progress"; case UIA_HyperlinkControlTypeId:return"link";
    default:return"element";
    }
}
static const char *cu_control_role(int t){
    switch(t){
    case UIA_ButtonControlTypeId:return"button"; case UIA_EditControlTypeId:return"textbox";
    case UIA_TextControlTypeId:return"StaticText"; case UIA_CheckBoxControlTypeId:return"checkbox";
    case UIA_RadioButtonControlTypeId:return"radio"; case UIA_ComboBoxControlTypeId:return"combobox";
    case UIA_ListControlTypeId:return"list"; case UIA_ListItemControlTypeId:return"listitem";
    case UIA_MenuControlTypeId:return"menu"; case UIA_MenuItemControlTypeId:return"menuitem";
    case UIA_TabControlTypeId:return"tab"; case UIA_TabItemControlTypeId:return"tabitem";
    case UIA_StatusBarControlTypeId:return"statusbar";
    case UIA_WindowControlTypeId:return"window"; case UIA_DocumentControlTypeId:return"document";
    case UIA_PaneControlTypeId:case UIA_GroupControlTypeId:case UIA_CustomControlTypeId:return"generic";
    case UIA_TreeControlTypeId:return"tree";
    case UIA_TreeItemControlTypeId:return"treeitem"; case UIA_SliderControlTypeId:return"slider";
    case UIA_ProgressBarControlTypeId:return"progress"; case UIA_HyperlinkControlTypeId:return"link";
    case UIA_ImageControlTypeId:return"image"; case UIA_TableControlTypeId:return"table";
    case UIA_DataGridControlTypeId:return"grid"; case UIA_HeaderItemControlTypeId:return"columnheader";
    case UIA_SeparatorControlTypeId:return"separator";
    default:return"generic";
    }
}
static HRESULT cu_cached(IUIAutomationElement *e,PROPERTYID id,VARIANT *value){VariantInit(value);return IUIAutomationElement_GetCachedPropertyValue(e,id,value);}
static int cu_cached_bool(IUIAutomationElement *e,PROPERTYID id,BOOL *out){VARIANT v;HRESULT hr=cu_cached(e,id,&v);int ok=SUCCEEDED(hr)&&V_VT(&v)==VT_BOOL;if(ok)*out=V_BOOL(&v)!=VARIANT_FALSE;VariantClear(&v);return ok;}
static int cu_cached_int(IUIAutomationElement *e,PROPERTYID id,int *out){VARIANT v;HRESULT hr=cu_cached(e,id,&v);int ok=SUCCEEDED(hr)&&(V_VT(&v)==VT_I4||V_VT(&v)==VT_INT);if(ok)*out=V_I4(&v);VariantClear(&v);return ok;}
static void cu_cached_bstr(IUIAutomationElement *e,PROPERTYID id,char *out,size_t cap,int *truncated){VARIANT v;HRESULT hr=cu_cached(e,id,&v);if(SUCCEEDED(hr)&&V_VT(&v)==VT_BSTR)cu_wide_copy(out,cap,V_BSTR(&v),SysStringLen(V_BSTR(&v)),truncated);VariantClear(&v);}
static int cu_aria_bool(const char *properties,const char *name,BOOL *out){size_t n=strlen(name);for(const char *p=properties;*p;){while(*p==' '||*p==';')p++;if(_strnicmp(p,name,n)||p[n]!='='){while(*p&&*p!=';')p++;continue;}p+=n+1;if(!_strnicmp(p,"true",4)){*out=TRUE;return 1;}if(!_strnicmp(p,"false",5)){*out=FALSE;return 1;}while(*p&&*p!=';')p++;}return 0;}
static int cu_cached_level(IUIAutomationElement *e,int *out){
    VARIANT v;HRESULT hr=cu_cached(e,UIA_LevelPropertyId,&v);int ok=0;
    if(SUCCEEDED(hr)&&V_VT(&v)==VT_I4){*out=V_I4(&v);ok=1;}
    else if(SUCCEEDED(hr)&&V_VT(&v)==VT_BSTR){char text[32]={0};cu_wide_copy(text,sizeof(text),V_BSTR(&v),SysStringLen(V_BSTR(&v)),NULL);char *end=NULL;long level=strtol(text,&end,10);if(end!=text&&!*end){*out=(int)level;ok=1;}}
    VariantClear(&v);return ok;
}
static const char *cu_landmark_role(int value){
    switch(value){case UIA_FormLandmarkTypeId:return"form";case UIA_MainLandmarkTypeId:return"main";case UIA_NavigationLandmarkTypeId:return"navigation";case UIA_SearchLandmarkTypeId:return"search";default:return NULL;}
}
static const char *cu_localized_landmark(const char *value){
    if(!_stricmp(value,"form")||!_stricmp(value,"form landmark"))return"form";
    if(!_stricmp(value,"main")||!_stricmp(value,"main landmark"))return"main";
    if(!_stricmp(value,"navigation")||!_stricmp(value,"navigation landmark"))return"navigation";
    if(!_stricmp(value,"search")||!_stricmp(value,"search landmark"))return"search";
    return NULL;
}
static void cu_role(IUIAutomationElement *e,int control,CUElement *o,int browser){
    char aria[CU_NAME]={0},localized[CU_NAME]={0};int level=0,landmark=0,truncated=0;
    if(cu_cached_level(e,&level)){o->level=level;o->has_level=1;}
    if(!browser){strncpy(o->role,cu_legacy_role(control),sizeof(o->role)-1);return;}
    cu_cached_bstr(e,UIA_AriaRolePropertyId,aria,sizeof(aria),&truncated);
    if(aria[0]){
        const char *role=!_stricmp(aria,"img")?"image":!_stricmp(aria,"presentation")?"none":aria;
        strncpy(o->role,role,sizeof(o->role)-1);strcpy(o->role_source,"aria_role");return;
    }
    if(o->has_level&&level>0){strcpy(o->role,"heading");strcpy(o->role_source,"heading_level");return;}
    if(cu_cached_int(e,UIA_LandmarkTypePropertyId,&landmark)){
        const char *role=cu_landmark_role(landmark);
        if(role){strncpy(o->role,role,sizeof(o->role)-1);strcpy(o->role_source,"landmark_type");return;}
    }
    cu_cached_bstr(e,UIA_LocalizedLandmarkTypePropertyId,localized,sizeof(localized),&truncated);
    const char *role=cu_localized_landmark(localized);
    if(role){strncpy(o->role,role,sizeof(o->role)-1);strcpy(o->role_source,"localized_landmark_type");return;}
    strncpy(o->role,cu_control_role(control),sizeof(o->role)-1);strcpy(o->role_source,"control_type");
}
static int cu_has(IUIAutomationElement *e,PROPERTYID property){BOOL value=FALSE;return cu_cached_bool(e,property,&value)&&value;}
static void cu_add_pattern(char *out,size_t cap,const char *name){if(out[0])strncat(out,",",cap-strlen(out)-1);strncat(out,name,cap-strlen(out)-1);}
static void cu_patterns(IUIAutomationElement *e,char *out,size_t cap){
    out[0]=0;
    if(cu_has(e,UIA_IsInvokePatternAvailablePropertyId))cu_add_pattern(out,cap,"invoke");
    if(cu_has(e,UIA_IsValuePatternAvailablePropertyId))cu_add_pattern(out,cap,"value");
    if(cu_has(e,UIA_IsTogglePatternAvailablePropertyId))cu_add_pattern(out,cap,"toggle");
    if(cu_has(e,UIA_IsSelectionItemPatternAvailablePropertyId))cu_add_pattern(out,cap,"select");
    if(cu_has(e,UIA_IsExpandCollapsePatternAvailablePropertyId))cu_add_pattern(out,cap,"expand_collapse");
    if(cu_has(e,UIA_IsScrollItemPatternAvailablePropertyId))cu_add_pattern(out,cap,"scroll_into_view");
    if(cu_has(e,UIA_IsScrollPatternAvailablePropertyId))cu_add_pattern(out,cap,"scroll");
    if(cu_has(e,UIA_IsTextPatternAvailablePropertyId))cu_add_pattern(out,cap,"text");
}
static HRESULT cu_cached_id(IUIAutomationElement *e,char *out,size_t cap){
    VARIANT v;HRESULT hr=cu_cached(e,UIA_RuntimeIdPropertyId,&v);if(FAILED(hr)||V_VT(&v)!=(VT_ARRAY|VT_I4)){VariantClear(&v);return FAILED(hr)?hr:E_FAIL;}
    SAFEARRAY *a=V_ARRAY(&v);LONG lo=0,hi=-1;if(FAILED(SafeArrayGetLBound(a,1,&lo))||FAILED(SafeArrayGetUBound(a,1,&hi))){VariantClear(&v);return E_FAIL;}
    int used=snprintf(out,cap,"uia:");for(LONG i=lo;i<=hi;i++){LONG value=0;SafeArrayGetElement(a,&i,&value);int n=snprintf(out+used,cap-(size_t)used,"%s%d",i==lo?"":",",value);if(n<0||(size_t)(used+n)>=cap){VariantClear(&v);out[0]=0;return E_BOUNDS;}used+=n;}
    VariantClear(&v);return S_OK;
}
static void cu_element(IUIAutomationElement *e,const char *parent,CUElement *o,int browser){
    memset(o,0,sizeof(*o));cu_cached_id(e,o->id,sizeof(o->id));strncpy(o->parent_id,parent,sizeof(o->parent_id)-1);
    BSTR b=NULL;int value=0;BOOL flag=FALSE,password=TRUE;RECT r={0};o->password=TRUE;
    if(SUCCEEDED(IUIAutomationElement_get_CachedName(e,&b)))cu_wide(o->name,sizeof(o->name),b,&o->text_truncated);
    cu_cached_bstr(e,UIA_FullDescriptionPropertyId,o->description,sizeof(o->description),&o->text_truncated);
    if(!o->description[0])cu_cached_bstr(e,UIA_HelpTextPropertyId,o->description,sizeof(o->description),&o->text_truncated);
    if(SUCCEEDED(IUIAutomationElement_get_CachedControlType(e,&value)))cu_role(e,value,o,browser);
    if(SUCCEEDED(IUIAutomationElement_get_CachedAutomationId(e,&b)))cu_wide(o->automation_id,sizeof(o->automation_id),b,&o->text_truncated);
    if(SUCCEEDED(IUIAutomationElement_get_CachedClassName(e,&b)))cu_wide(o->class_name,sizeof(o->class_name),b,&o->text_truncated);
    if(SUCCEEDED(IUIAutomationElement_get_CachedIsEnabled(e,&flag)))o->enabled=flag;
    if(SUCCEEDED(IUIAutomationElement_get_CachedHasKeyboardFocus(e,&flag)))o->focused=flag;
    if(cu_cached_bool(e,UIA_IsKeyboardFocusablePropertyId,&flag)){o->has_focusable=1;o->focusable=flag;}
    if(SUCCEEDED(IUIAutomationElement_get_CachedIsOffscreen(e,&flag)))o->offscreen=flag;
    if(cu_cached_bool(e,UIA_IsRequiredForFormPropertyId,&flag)){o->has_required=1;o->required=flag;}
    if(!strcmp(o->role,"textbox")){char properties[CU_NAME]={0};cu_cached_bstr(e,UIA_AriaPropertiesPropertyId,properties,sizeof(properties),&o->text_truncated);o->has_multiline=1;o->multiline=cu_aria_bool(properties,"multiline",&flag)&&flag;}
    if(SUCCEEDED(IUIAutomationElement_get_CachedIsPassword(e,&password)))o->password=password;
    if(SUCCEEDED(IUIAutomationElement_get_CachedBoundingRectangle(e,&r)))cu_rect(r,&o->x,&o->y,&o->width,&o->height);
    cu_patterns(e,o->patterns,sizeof(o->patterns));
    if(cu_has(e,UIA_IsTogglePatternAvailablePropertyId)&&cu_cached_int(e,UIA_ToggleToggleStatePropertyId,&value)){if(value==ToggleState_On)strcpy(o->toggle_state,"on");else if(value==ToggleState_Off)strcpy(o->toggle_state,"off");else strcpy(o->toggle_state,"indeterminate");}
    if(cu_has(e,UIA_IsSelectionItemPatternAvailablePropertyId)&&cu_cached_bool(e,UIA_SelectionItemIsSelectedPropertyId,&flag)){o->has_selected=1;o->selected=flag;}
    if(cu_has(e,UIA_IsExpandCollapsePatternAvailablePropertyId)&&cu_cached_int(e,UIA_ExpandCollapseExpandCollapseStatePropertyId,&value)){if(value==ExpandCollapseState_Expanded)strcpy(o->expand_state,"expanded");else if(value==ExpandCollapseState_Collapsed)strcpy(o->expand_state,"collapsed");else if(value==ExpandCollapseState_PartiallyExpanded)strcpy(o->expand_state,"partially_expanded");else strcpy(o->expand_state,"leaf");}
    if(!o->password&&cu_has(e,UIA_IsValuePatternAvailablePropertyId)){if(cu_cached_bool(e,UIA_ValueIsReadOnlyPropertyId,&flag)){o->has_read_only=1;o->read_only=flag;}cu_cached_bstr(e,UIA_ValueValuePropertyId,o->value,sizeof(o->value),&o->text_truncated);}
}typedef struct{IUIAutomationElement *e;char parent[CU_ID];} CUNode;

static int cu_create(IUIAutomation **out,char *cause,size_t cap){HRESULT hr=CoCreateInstance(&cu_clsid,NULL,CLSCTX_INPROC_SERVER,&IID_IUIAutomation,(void**)out);if(FAILED(hr)){cu_err(cause,cap,"uia_unavailable");return 0;}return 1;}
/* subtree=1 prefetches the whole subtree in ONE cross-process call; the walk
 * then reads cached children locally. Walking with a TreeWalker costs two
 * cross-process calls per node, which took 11.7-15 s on a CEF window.
 * browser=1 (the browser accessibility read) walks the raw view, where
 * Chromium exposes text and structure; computer_use keeps the control view. */
static int cu_create_inspect_cache(IUIAutomation *a,IUIAutomationCacheRequest **out,int subtree,int browser){
    if(FAILED(IUIAutomation_CreateCacheRequest(a,out))||!*out)return 0;
    PROPERTYID properties[]={UIA_RuntimeIdPropertyId,UIA_NamePropertyId,UIA_FullDescriptionPropertyId,UIA_HelpTextPropertyId,UIA_ControlTypePropertyId,UIA_AriaRolePropertyId,UIA_AriaPropertiesPropertyId,UIA_LevelPropertyId,UIA_LandmarkTypePropertyId,UIA_LocalizedLandmarkTypePropertyId,UIA_AutomationIdPropertyId,UIA_ClassNamePropertyId,UIA_IsEnabledPropertyId,UIA_HasKeyboardFocusPropertyId,UIA_IsKeyboardFocusablePropertyId,UIA_IsRequiredForFormPropertyId,UIA_IsOffscreenPropertyId,UIA_IsPasswordPropertyId,UIA_BoundingRectanglePropertyId,UIA_IsInvokePatternAvailablePropertyId,UIA_IsValuePatternAvailablePropertyId,UIA_IsTogglePatternAvailablePropertyId,UIA_IsSelectionItemPatternAvailablePropertyId,UIA_IsExpandCollapsePatternAvailablePropertyId,UIA_IsScrollItemPatternAvailablePropertyId,UIA_IsScrollPatternAvailablePropertyId,UIA_IsTextPatternAvailablePropertyId,UIA_ValueValuePropertyId,UIA_ValueIsReadOnlyPropertyId,UIA_ToggleToggleStatePropertyId,UIA_SelectionItemIsSelectedPropertyId,UIA_ExpandCollapseExpandCollapseStatePropertyId};
    if(FAILED(IUIAutomationCacheRequest_put_TreeScope(*out,subtree?TreeScope_Subtree:TreeScope_Element)))goto failed;
    if(subtree){
        IUIAutomationCondition *view=NULL;HRESULT hr;
        hr=browser?IUIAutomation_get_RawViewCondition(a,&view):IUIAutomation_get_ControlViewCondition(a,&view);
        if(FAILED(hr)||!view)goto failed;
        hr=IUIAutomationCacheRequest_put_TreeFilter(*out,view);IUIAutomationCondition_Release(view);
        if(FAILED(hr))goto failed;
    }
    for(size_t i=0;i<sizeof(properties)/sizeof(properties[0]);i++)if(FAILED(IUIAutomationCacheRequest_AddProperty(*out,properties[i])))goto failed;
    return 1;
failed:IUIAutomationCacheRequest_Release(*out);*out=NULL;return 0;
}
static int cu_inspect_cached(IUIAutomation *a,HWND h,int max,CUElement *out,int *count,int *truncated,int browser){
    IUIAutomationCacheRequest *cache=NULL;if(!cu_create_inspect_cache(a,&cache,1,browser))return 0;
    IUIAutomationElement *root=NULL;HRESULT hr=IUIAutomation_ElementFromHandleBuildCache(a,h,cache,&root);
    IUIAutomationCacheRequest_Release(cache);
    if(FAILED(hr)||!root)return 0;
    CUNode *stack=calloc((size_t)max,sizeof(*stack));
    if(!stack){IUIAutomationElement_Release(root);return 0;}
    int sp=0,n=0;stack[sp++]=(CUNode){root,""};*truncated=0;
    while(sp>0&&n<max){
        CUNode node=stack[--sp];CUElement *dst=&out[n++];cu_element(node.e,node.parent,dst,browser);
        if(!dst->id[0]){IUIAutomationElement_Release(node.e);*truncated=1;continue;}
        IUIAutomationElementArray *kids=NULL;
        if(SUCCEEDED(IUIAutomationElement_GetCachedChildren(node.e,&kids))&&kids){
            int len=0;IUIAutomationElementArray_get_Length(kids,&len);
            int take=len;if(take>max-sp){take=max-sp;*truncated=1;}
            for(int i=take-1;i>=0;i--){ /* retain the first children, in document order */
                IUIAutomationElement *child=NULL;
                if(SUCCEEDED(IUIAutomationElementArray_GetElement(kids,i,&child))&&child){CUNode q={0};q.e=child;strncpy(q.parent,dst->id,sizeof(q.parent)-1);stack[sp++]=q;}
            }
            IUIAutomationElementArray_Release(kids);
        }
        IUIAutomationElement_Release(node.e);
    }
    if(sp>0)*truncated=1;
    while(sp>0){IUIAutomationElement *pending=stack[--sp].e;IUIAutomationElement_Release(pending);}
    free(stack);*count=n;return 1;
}
int cu_inspect(const char *id,int max,CUElement *out,int *count,int *truncated,char *cause,size_t cap,int browser){
    if(max<1||max>50000){cu_err(cause,cap,"max_nodes_out_of_range");return 0;}
    CUWindow w={0};if(!cu_validate_window(id,&w)){cu_err(cause,cap,"window_stale_or_invalid");return 0;}
    IUIAutomation *a=NULL;if(!cu_create(&a,cause,cap))return 0;
    if(cu_inspect_cached(a,(HWND)(uintptr_t)_strtoui64(id,NULL,10),max,out,count,truncated,browser)){IUIAutomation_Release(a);return 1;}
    /* Fallback: the per-node walk, if the provider refused a subtree cache. */
    IUIAutomationCacheRequest *cache=NULL;if(!cu_create_inspect_cache(a,&cache,0,browser)){IUIAutomation_Release(a);cu_err(cause,cap,"uia_cache_request_failed");return 0;}
    IUIAutomationElement *root=NULL;HRESULT hr=IUIAutomation_ElementFromHandleBuildCache(a,(HWND)(uintptr_t)_strtoui64(id,NULL,10),cache,&root);
    if(FAILED(hr)||!root){IUIAutomationCacheRequest_Release(cache);IUIAutomation_Release(a);cu_err(cause,cap,"window_element_unavailable");return 0;}
    IUIAutomationTreeWalker *walker=NULL;hr=browser?IUIAutomation_get_RawViewWalker(a,&walker):IUIAutomation_get_ControlViewWalker(a,&walker);
    if(FAILED(hr)||!walker){IUIAutomationElement_Release(root);IUIAutomationCacheRequest_Release(cache);IUIAutomation_Release(a);cu_err(cause,cap,"uia_tree_walker_unavailable");return 0;}
    CUNode *stack=calloc((size_t)max,sizeof(*stack));
    if(!stack){IUIAutomationElement_Release(root);IUIAutomationTreeWalker_Release(walker);IUIAutomationCacheRequest_Release(cache);IUIAutomation_Release(a);cu_err(cause,cap,"uia_traversal_allocation_failed");return 0;}
    int sp=0,n=0;stack[sp++]=(CUNode){root,""};*truncated=0;
    while(sp>0&&n<max){
        CUNode node=stack[--sp];CUElement *dst=&out[n++];cu_element(node.e,node.parent,dst,browser);
        if(!dst->id[0]){IUIAutomationElement_Release(node.e);*truncated=1;continue;}
        IUIAutomationElement *child=NULL;
        if(SUCCEEDED(IUIAutomationTreeWalker_GetFirstChildElementBuildCache(walker,node.e,cache,&child))&&child){
            int siblings=0,start=sp;
            while(child&&siblings<max){
                IUIAutomationElement *next=NULL;IUIAutomationTreeWalker_GetNextSiblingElementBuildCache(walker,child,cache,&next);
                if(sp>=max){IUIAutomationElement_Release(child);if(next)IUIAutomationElement_Release(next);child=NULL;*truncated=1;break;}
                CUNode q={0};q.e=child;strncpy(q.parent,dst->id,sizeof(q.parent)-1);stack[sp++]=q;child=next;siblings++;
            }
            if(child){IUIAutomationElement_Release(child);*truncated=1;}
            /* Siblings arrived first-to-last; reverse only this batch for DFS. */
            for(int lo=start,hi=sp-1;lo<hi;lo++,hi--){CUNode q=stack[lo];stack[lo]=stack[hi];stack[hi]=q;}
        }
        IUIAutomationElement_Release(node.e);
    }
    if(sp>0)*truncated=1;
    while(sp>0){IUIAutomationElement *pending=stack[--sp].e;IUIAutomationElement_Release(pending);}
    free(stack);*count=n;IUIAutomationTreeWalker_Release(walker);IUIAutomationCacheRequest_Release(cache);IUIAutomation_Release(a);return 1;
}
static int cu_parse_id(const char *id,SAFEARRAY **out){
    if(strncmp(id,"uia:",4))return 0;LONG values[64];int count=0;const char *p=id+4;
    while(*p&&count<64){char *end=NULL;long value=strtol(p,&end,10);if(end==p)return 0;values[count++]=(LONG)value;if(!*end){p=end;break;}if(*end!=',')return 0;p=end+1;if(!*p)return 0;}
    if(!count||*p)return 0;SAFEARRAY *array=SafeArrayCreateVector(VT_I4,0,count);if(!array)return 0;
    for(LONG i=0;i<count;i++)SafeArrayPutElement(array,&i,&values[i]);*out=array;return 1;
}
static IUIAutomationElement *cu_find(IUIAutomation *a,const char *id,HWND h){
    IUIAutomationElement *root=NULL,*found=NULL;SAFEARRAY *rid=NULL;VARIANT value;VariantInit(&value);
    if(!cu_parse_id(id,&rid))return NULL;if(FAILED(IUIAutomation_ElementFromHandle(a,h,&root)))goto done;
    value.vt=VT_ARRAY|VT_I4;value.parray=rid;IUIAutomationCondition *condition=NULL;
    if(SUCCEEDED(IUIAutomation_CreatePropertyCondition(a,UIA_RuntimeIdPropertyId,value,&condition))&&condition)IUIAutomationElement_FindFirst(root,TreeScope_Subtree,condition,&found);
    if(condition)IUIAutomationCondition_Release(condition);IUIAutomationElement_Release(root);
done: VariantClear(&value);return found;
}
static HRESULT cu_text_from(IUIAutomationElement *e,char *out,size_t cap,int *truncated){
    IUIAutomationTextPattern *pattern=NULL;HRESULT hr=IUIAutomationElement_GetCurrentPatternAs(e,UIA_TextPatternId,&IID_IUIAutomationTextPattern,(void**)&pattern);
    if(FAILED(hr)||!pattern)return E_NOINTERFACE;IUIAutomationTextRange *range=NULL;hr=IUIAutomationTextPattern_get_DocumentRange(pattern,&range);IUIAutomationTextPattern_Release(pattern);
    if(FAILED(hr)||!range)return hr;BSTR value=NULL;LONG maxChars=8193;hr=IUIAutomationTextRange_GetText(range,maxChars,&value);IUIAutomationTextRange_Release(range);
    if(SUCCEEDED(hr)&&value){UINT chars=SysStringLen(value);*truncated=chars>8192;if(chars>8192)chars=8192;WideCharToMultiByte(CP_UTF8,0,value,(int)chars,out,(int)cap-1,NULL,NULL);out[cap-1]=0;SysFreeString(value);}return hr;
}
static HRESULT cu_pattern(IUIAutomationElement *e,int pattern,REFIID iid,IUnknown **out){
    *out=NULL;HRESULT hr=IUIAutomationElement_GetCurrentPatternAs(e,pattern,iid,(void**)out);
    return SUCCEEDED(hr)&&!*out?E_NOINTERFACE:hr;
}
int cu_inspect_text(const char *id,const char *element,char *out,size_t outcap,int *truncated){
    CUWindow window={0};if(!cu_validate_window(id,&window))return 0;
    *truncated=0;out[0]=0;IUIAutomation *a=NULL;char cause[32];if(!cu_create(&a,cause,sizeof(cause)))return 0;
    HWND h=(HWND)(uintptr_t)_strtoui64(id,NULL,10);IUIAutomationElement *e=NULL;
    if(element&&element[0])e=cu_find(a,element,h);else IUIAutomation_ElementFromHandle(a,h,&e);
    BOOL password=TRUE;HRESULT hr=e?IUIAutomationElement_get_CurrentIsPassword(e,&password):E_NOINTERFACE;
    if(SUCCEEDED(hr)&&!password)hr=cu_text_from(e,out,outcap,truncated);
    else{out[0]=0;if(SUCCEEDED(hr))hr=E_ACCESSDENIED;}
    if(e)IUIAutomationElement_Release(e);IUIAutomation_Release(a);return SUCCEEDED(hr);
}
int cu_uia_action(const char *id,const char *element,const char *action,const wchar_t *text,int dx,int dy,int *possible,char *cause,size_t cap){
    *possible=0;CUWindow w={0};if(!cu_validate_window(id,&w)){cu_err(cause,cap,"window_stale_or_invalid");return 0;}
    IUIAutomation *a=NULL;if(!cu_create(&a,cause,cap))return 0;HWND h=(HWND)(uintptr_t)_strtoui64(id,NULL,10);
    IUIAutomationElement *e=cu_find(a,element,h);if(!e){IUIAutomation_Release(a);cu_err(cause,cap,"element_missing_or_stale");return 0;}
    CUWindow current={0};if(!cu_validate_window(id,&current)){IUIAutomationElement_Release(e);IUIAutomation_Release(a);cu_err(cause,cap,"window_stale_or_invalid");return 0;}
    HRESULT hr=E_NOTIMPL;IUnknown *p=NULL;BSTR b=NULL;
    if(!strcmp(action,"focus")){*possible=1;hr=IUIAutomationElement_SetFocus(e);}
    else if(!strcmp(action,"invoke")&&SUCCEEDED((hr=cu_pattern(e,UIA_InvokePatternId,&IID_IUIAutomationInvokePattern,&p)))){*possible=1;hr=IUIAutomationInvokePattern_Invoke((IUIAutomationInvokePattern*)p);}
    else if(!strcmp(action,"set_value")&&SUCCEEDED((hr=cu_pattern(e,UIA_ValuePatternId,&IID_IUIAutomationValuePattern,&p)))){b=SysAllocString(text?text:L"");if(b){*possible=1;hr=IUIAutomationValuePattern_SetValue((IUIAutomationValuePattern*)p,b);}else hr=E_OUTOFMEMORY;}
    else if(!strcmp(action,"toggle")&&SUCCEEDED((hr=cu_pattern(e,UIA_TogglePatternId,&IID_IUIAutomationTogglePattern,&p)))){*possible=1;hr=IUIAutomationTogglePattern_Toggle((IUIAutomationTogglePattern*)p);}
    else if(!strcmp(action,"select")&&SUCCEEDED((hr=cu_pattern(e,UIA_SelectionItemPatternId,&IID_IUIAutomationSelectionItemPattern,&p)))){*possible=1;hr=IUIAutomationSelectionItemPattern_Select((IUIAutomationSelectionItemPattern*)p);}
    else if((!strcmp(action,"expand")||!strcmp(action,"collapse"))&&SUCCEEDED((hr=cu_pattern(e,UIA_ExpandCollapsePatternId,&IID_IUIAutomationExpandCollapsePattern,&p)))){*possible=1;hr=!strcmp(action,"expand")?IUIAutomationExpandCollapsePattern_Expand((IUIAutomationExpandCollapsePattern*)p):IUIAutomationExpandCollapsePattern_Collapse((IUIAutomationExpandCollapsePattern*)p);}
    else if(!strcmp(action,"scroll_into_view")&&SUCCEEDED((hr=cu_pattern(e,UIA_ScrollItemPatternId,&IID_IUIAutomationScrollItemPattern,&p)))){*possible=1;hr=IUIAutomationScrollItemPattern_ScrollIntoView((IUIAutomationScrollItemPattern*)p);}
    else if(!strcmp(action,"scroll")&&SUCCEEDED((hr=cu_pattern(e,UIA_ScrollPatternId,&IID_IUIAutomationScrollPattern,&p)))){enum ScrollAmount x=dx<0?ScrollAmount_SmallDecrement:(dx>0?ScrollAmount_SmallIncrement:ScrollAmount_NoAmount);enum ScrollAmount y=dy<0?ScrollAmount_SmallDecrement:(dy>0?ScrollAmount_SmallIncrement:ScrollAmount_NoAmount);*possible=1;hr=IUIAutomationScrollPattern_Scroll((IUIAutomationScrollPattern*)p,x,y);}
    if(b)SysFreeString(b);if(p)IUnknown_Release(p);IUIAutomationElement_Release(e);IUIAutomation_Release(a);
    if(FAILED(hr)){
        if(hr==E_NOTIMPL)cu_err(cause,cap,"uia_pattern_unavailable");
        else if(hr==E_ACCESSDENIED)snprintf(cause,cap,"uia_access_denied:0x%08lx",(unsigned long)hr);
        else snprintf(cause,cap,"uia_action_failed:0x%08lx",(unsigned long)hr);
        return 0;
    }
    return 1;
}
