//go:build windows && cgo

#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <stdlib.h>
#include <string.h>
#include <wchar.h>
#include "native_win.h"

#define CU_MARKER ((ULONG_PTR)0x47524d4c)

static void cu_input_error(char *out,size_t cap,const char *s){if(cap){strncpy(out,s,cap-1);out[cap-1]=0;}}
static int cu_target_current(const char *id,HWND h){CUWindow current={0};return cu_validate_window(id,&current)&&GetForegroundWindow()==h;}
static int cu_foreground(const char *id,HWND h,int *possible,char *cause,size_t cap){
    BOOL minimized=IsIconic(h);
    if(!minimized&&cu_target_current(id,h))return 1;
    CUWindow current={0};
    if(!cu_validate_window(id,&current)){cu_input_error(cause,cap,"window_stale_or_invalid");return 0;}
    if(minimized)ShowWindowAsync(h,SW_SHOWNOACTIVATE);
    *possible=1;
    SetForegroundWindow(h);
    ULONGLONG deadline=GetTickCount64()+250;
    do{
        if(cu_target_current(id,h))return 1;
        Sleep(10);
    }while(GetTickCount64()<deadline);
    /* Windows' foreground lock refuses SetForegroundWindow from a process that
     * is not the foreground one (this helper never is), so an unfocused target
     * stayed behind: target_foreground_failed on every first click of a
     * driver run. Sharing the foreground thread's input state for the call is
     * the standard keystroke-free way past it; detach immediately after. */
    HWND fg=GetForegroundWindow();
    DWORD fgThread=fg?GetWindowThreadProcessId(fg,NULL):0,self=GetCurrentThreadId();
    BOOL attached=fgThread&&fgThread!=self&&AttachThreadInput(self,fgThread,TRUE);
    BringWindowToTop(h);
    SetForegroundWindow(h);
    if(attached)AttachThreadInput(self,fgThread,FALSE);
    deadline=GetTickCount64()+1000;
    do{
        if(cu_target_current(id,h))return 1;
        Sleep(10);
    }while(GetTickCount64()<deadline);
    cu_input_error(cause,cap,attached?"target_foreground_failed":"target_foreground_failed_unattached");
    return 0;
}
static int cu_check(HWND h,const RECT *expected,RECT *current){return expected&&GetWindowRect(h,current)&&EqualRect(expected,current);}
static int cu_screen_point(const RECT *r,int x,int y,POINT *p){p->x=r->left+x;p->y=r->top+y;return p->x>=r->left&&p->x<r->right&&p->y>=r->top&&p->y<r->bottom;}
static int cu_send(const char *id,HWND target,INPUT *in,UINT count){
    if(target&&!cu_target_current(id,target))return 0;
    for(UINT i=0;i<count;i++){
        if(in[i].type==INPUT_MOUSE)in[i].mi.dwExtraInfo=CU_MARKER;
        else in[i].ki.dwExtraInfo=CU_MARKER;
    }
    return (int)SendInput(count,in,sizeof(INPUT));
}
static int cu_modifiers_active(void){
    return (GetAsyncKeyState(VK_SHIFT)&0x8000)||(GetAsyncKeyState(VK_LSHIFT)&0x8000)||
           (GetAsyncKeyState(VK_RSHIFT)&0x8000)||(GetAsyncKeyState(VK_CONTROL)&0x8000)||
           (GetAsyncKeyState(VK_LCONTROL)&0x8000)||(GetAsyncKeyState(VK_RCONTROL)&0x8000)||
           (GetAsyncKeyState(VK_MENU)&0x8000)||(GetAsyncKeyState(VK_LMENU)&0x8000)||
           (GetAsyncKeyState(VK_RMENU)&0x8000)||(GetAsyncKeyState(VK_LWIN)&0x8000)||
           (GetAsyncKeyState(VK_RWIN)&0x8000);
}
static WORD cu_vk(const char *s){
    if(!strcmp(s,"ENTER"))return VK_RETURN;if(!strcmp(s,"ESC")||!strcmp(s,"ESCAPE"))return VK_ESCAPE;
    if(!strcmp(s,"TAB"))return VK_TAB;if(!strcmp(s,"SPACE"))return VK_SPACE;if(!strcmp(s,"BACKSPACE"))return VK_BACK;
    if(!strcmp(s,"DELETE"))return VK_DELETE;if(!strcmp(s,"UP"))return VK_UP;if(!strcmp(s,"DOWN"))return VK_DOWN;
    if(!strcmp(s,"LEFT"))return VK_LEFT;if(!strcmp(s,"RIGHT"))return VK_RIGHT;if(!strcmp(s,"HOME"))return VK_HOME;
    if(!strcmp(s,"END"))return VK_END;if(!strcmp(s,"PAGEUP"))return VK_PRIOR;if(!strcmp(s,"PAGEDOWN"))return VK_NEXT;
    if(!strcmp(s,"CTRL")||!strcmp(s,"CONTROL"))return VK_CONTROL;if(!strcmp(s,"ALT"))return VK_MENU;
    if(!strcmp(s,"SHIFT"))return VK_SHIFT;if(!strcmp(s,"WIN"))return VK_LWIN;
    if(s[0]=='F'&&s[1]){char *end=NULL;long n=strtol(s+1,&end,10);if(end!=s+1&&*end==0&&n>=1&&n<=24)return (WORD)(VK_F1+n-1);}
    if(strlen(s)==1){unsigned char c=(unsigned char)s[0];if(c>='a'&&c<='z')c=(unsigned char)(c-'a'+'A');if((c>='A'&&c<='Z')||(c>='0'&&c<='9'))return (WORD)c;}
    return 0;
}
static int cu_parse_chord(const char *key,WORD keys[8],int *count){
    char copy[128];if(!key||strlen(key)>=sizeof(copy))return 0;strcpy(copy,key);
    int n=0;char *ctx=NULL;
    for(char *part=strtok_s(copy,"+",&ctx);part;part=strtok_s(NULL,"+",&ctx)){
        if(n>=8||(keys[n]=cu_vk(part))==0)return 0;n++;
    }
    *count=n;return n>0;
}
static void cu_keyup(WORD key){INPUT up={0};up.type=INPUT_KEYBOARD;up.ki.wVk=key;up.ki.dwFlags=KEYEVENTF_KEYUP;cu_send(NULL,NULL,&up,1);}
static int cu_key(const char *id,HWND target,const char *key,int *possible,char *cause,size_t cap){
    WORD keys[8];int n=0;if(!cu_parse_chord(key,keys,&n)){cu_input_error(cause,cap,"unsupported_key");return 0;}
    INPUT in[16]={0};
    for(int i=0;i<n;i++){in[i].type=INPUT_KEYBOARD;in[i].ki.wVk=keys[i];}
    for(int i=0;i<n;i++){int j=n-1-i;in[n+i].type=INPUT_KEYBOARD;in[n+i].ki.wVk=keys[j];in[n+i].ki.dwFlags=KEYEVENTF_KEYUP;}
    *possible=1;int sent=cu_send(id,target,in,(UINT)(n*2));
    if(sent!=(int)(n*2)){
        for(int i=0;i<n&&i<sent;i++)if(sent<=n+(n-1-i))cu_keyup(keys[i]);
        cu_input_error(cause,cap,"partial_key_input");return 0;
    }
    return 1;
}
static int cu_same_input_key(const INPUT *a,const INPUT *b){
    return a->type==INPUT_KEYBOARD&&b->type==INPUT_KEYBOARD&&a->ki.wVk==b->ki.wVk&&
        a->ki.wScan==b->ki.wScan&&((a->ki.dwFlags^b->ki.dwFlags)&~KEYEVENTF_KEYUP)==0;
}
static void cu_release_partial_segment(INPUT *events,int sent){
    INPUT held[64]={0};int count=0;
    for(int i=0;i<sent;i++){
        if(events[i].type!=INPUT_KEYBOARD)continue;
        if(events[i].ki.dwFlags&KEYEVENTF_KEYUP){
            for(int j=count-1;j>=0;j--)if(cu_same_input_key(&held[j],&events[i])){held[j]=held[--count];break;}
        }else held[count++]=events[i];
    }
    for(int i=count-1;i>=0;i--){INPUT up=held[i];up.ki.dwFlags|=KEYEVENTF_KEYUP;cu_send(NULL,NULL,&up,1);}
}
static int cu_send_text_segment(const char *id,HWND target,INPUT *events,UINT count,int *possible,char *cause,size_t cap){
    if(!cu_target_current(id,target)){cu_input_error(cause,cap,"target_foreground_changed");return 0;}
    if(cu_modifiers_active()){cu_input_error(cause,cap,"keyboard_modifiers_active");return 0;}
    *possible=1;int sent=cu_send(id,target,events,count);
    if(sent!=(int)count){cu_release_partial_segment(events,sent);cu_input_error(cause,cap,"partial_text_input");return 0;}
    return 1;
}
static UINT cu_unicode_events(INPUT *events,const wchar_t *text,size_t units){
    for(size_t i=0;i<units;i++){
        events[i*2].type=INPUT_KEYBOARD;events[i*2].ki.wScan=(WORD)text[i];events[i*2].ki.dwFlags=KEYEVENTF_UNICODE;
        events[i*2+1].type=INPUT_KEYBOARD;events[i*2+1].ki.wScan=(WORD)text[i];events[i*2+1].ki.dwFlags=KEYEVENTF_UNICODE|KEYEVENTF_KEYUP;
    }
    return (UINT)(units*2);
}
static int cu_text(const char *id,HWND target,const wchar_t *text,int *possible,char *cause,size_t cap){
    if(!text||!text[0]){cu_input_error(cause,cap,"empty_text");return 0;}
    size_t total=wcslen(text);if(total>8192){cu_input_error(cause,cap,"text_too_long");return 0;}
    /* Send one UTF-16 code unit per balanced pair, including each surrogate half.
       In Notepad, larger batches and one whole-scalar pair per call lost characters
       in the long mixed-corpus witness; one unit per call passed exact UIA and disk
       readback. Microsoft has documented a related queue-loss issue, but it does
       not establish the cause or fix for this Notepad behavior:
       https://github.com/microsoft/winappCli/pull/667 */
    size_t offset=0;int sentSegment=0;
    while(offset<total){
        if(sentSegment)Sleep(15);
        if(text[offset]=='\r'||text[offset]=='\n'){
            /* Unicode LF is ignored by Chromium editors. A balanced soft-break
               chord inserts a paragraph without activating Enter-to-submit. */
            if(!cu_key(id,target,"SHIFT+ENTER",possible,cause,cap))return 0;
            if(text[offset]=='\r'&&offset+1<total&&text[offset+1]=='\n')offset++;
            offset++;sentSegment=1;continue;
        }
        INPUT events[2]={0};UINT count=cu_unicode_events(events,text+offset,1);
        if(!cu_send_text_segment(id,target,events,count,possible,cause,cap))return 0;
        offset++;sentSegment=1;
    }
    return 1;
}
static int cu_mouse(const char *id,HWND target,DWORD flags,int *possible,char *cause,size_t cap){INPUT in={0};in.type=INPUT_MOUSE;in.mi.dwFlags=flags;*possible=1;if(cu_send(id,target,&in,1)!=1){cu_input_error(cause,cap,"partial_mouse_input");return 0;}return 1;}
static void cu_mouse_up(DWORD flag){INPUT in={0};in.type=INPUT_MOUSE;in.mi.dwFlags=flag;cu_send(NULL,NULL,&in,1);}
static DWORD cu_button_down(const char *button){return !strcmp(button,"right")?MOUSEEVENTF_RIGHTDOWN:(!strcmp(button,"middle")?MOUSEEVENTF_MIDDLEDOWN:MOUSEEVENTF_LEFTDOWN);}
static DWORD cu_button_up(const char *button){return !strcmp(button,"right")?MOUSEEVENTF_RIGHTUP:(!strcmp(button,"middle")?MOUSEEVENTF_MIDDLEUP:MOUSEEVENTF_LEFTUP);}
static LONG cu_absolute(int pixel,int metricOrigin,int metricExtent){
    int virtualOrigin=(int)GetSystemMetrics(metricOrigin);
    int virtualExtent=(int)GetSystemMetrics(metricExtent);
    if(virtualExtent<=1)return 0;
    LONG normalized=(LONG)(((int64_t)(pixel-virtualOrigin)*65535)/(virtualExtent-1));
    if(normalized<0)normalized=0;if(normalized>65535)normalized=65535;
    return normalized;
}
static int cu_drag(const char *id,HWND h,const RECT *expected,const POINT *from,const POINT *to,const char *button,int *possible,char *cause,size_t cap){
    enum { steps=8 };
    INPUT batch[steps+2]={0};
    batch[0].type=INPUT_MOUSE;batch[0].mi.dwFlags=cu_button_down(button);
    for(int i=1;i<=steps;i++){
        LONG px=from->x+(LONG)(((int64_t)(to->x-from->x)*i)/steps);
        LONG py=from->y+(LONG)(((int64_t)(to->y-from->y)*i)/steps);
        batch[i].type=INPUT_MOUSE;
        batch[i].mi.dx=cu_absolute((int)px,SM_XVIRTUALSCREEN,SM_CXVIRTUALSCREEN);
        batch[i].mi.dy=cu_absolute((int)py,SM_YVIRTUALSCREEN,SM_CYVIRTUALSCREEN);
        batch[i].mi.dwFlags=MOUSEEVENTF_MOVE|MOUSEEVENTF_ABSOLUTE|MOUSEEVENTF_VIRTUALDESK;
    }
    batch[steps+1].type=INPUT_MOUSE;batch[steps+1].mi.dwFlags=cu_button_up(button);
    if(!cu_target_current(id,h)||!SetCursorPos(from->x,from->y)){
        cu_input_error(cause,cap,"drag_start_failed");return 0;
    }
    RECT current={0};
    if(!cu_check(h,expected,&current)||!cu_target_current(id,h)){
        cu_input_error(cause,cap,"drag_target_changed");return 0;
    }
    *possible=1;
    int sent=cu_send(id,h,batch,(UINT)(steps+2));
    if(sent!=(steps+2)){
        if(sent>0&&sent<steps+2)cu_mouse_up(cu_button_up(button));
        cu_input_error(cause,cap,"partial_drag_input");return 0;
    }
    return 1;
}

static int cu_release_send(INPUT *events,UINT count,char *cause,size_t cap){
    if(cu_send(NULL,NULL,events,count)==(int)count)return 1;
    cu_input_error(cause,cap,"cleanup_input_unconfirmed");return 0;
}
static int cu_release_button(const char *releaseAction,const char *button,char *cause,size_t cap){
    const char *which=button&&button[0]?button:"left";
    if(!strcmp(releaseAction,"right_click"))which="right";
    if(strcmp(which,"left")&&strcmp(which,"middle")&&strcmp(which,"right")){
        cu_input_error(cause,cap,"cleanup_input_unconfirmed");return 0;
    }
    INPUT up={0};up.type=INPUT_MOUSE;up.mi.dwFlags=cu_button_up(which);
    return cu_release_send(&up,1,cause,cap);
}
static int cu_release_text(const wchar_t *text,char *cause,size_t cap){
    size_t total=text?wcslen(text):0;if(total>8192){cu_input_error(cause,cap,"cleanup_input_unconfirmed");return 0;}
    if(text&&(wcschr(text,'\r')||wcschr(text,'\n'))){
        INPUT softBreakUps[2]={0};softBreakUps[0].type=softBreakUps[1].type=INPUT_KEYBOARD;
        softBreakUps[0].ki.wVk=VK_RETURN;softBreakUps[1].ki.wVk=VK_SHIFT;
        softBreakUps[0].ki.dwFlags=softBreakUps[1].ki.dwFlags=KEYEVENTF_KEYUP;
        if(!cu_release_send(softBreakUps,2,cause,cap))return 0;
    }
    INPUT events[64]={0};UINT count=0;
    for(size_t offset=0;offset<total;){
        WCHAR ch=text[offset];int units=(ch>=0xd800&&ch<=0xdbff&&offset+1<total&&text[offset+1]>=0xdc00&&text[offset+1]<=0xdfff)?2:1;
        for(int i=0;i<units;i++){events[count].type=INPUT_KEYBOARD;events[count].ki.wScan=(WORD)text[offset+i];events[count++].ki.dwFlags=KEYEVENTF_UNICODE|KEYEVENTF_KEYUP;}
        offset+=(size_t)units;
        if(count>60||offset==total){if(!cu_release_send(events,count,cause,cap))return 0;memset(events,0,sizeof(events));count=0;}
    }
    return 1;
}
int cu_release_input(const char *releaseAction,const char *key,const char *button,const wchar_t *text,char *cause,size_t cap){
    if(!releaseAction||!releaseAction[0])return 1;
    if(!strcmp(releaseAction,"key")){
        WORD keys[8];int n=0;if(!cu_parse_chord(key,keys,&n)){cu_input_error(cause,cap,"cleanup_input_unconfirmed");return 0;}
        INPUT ups[8]={0};for(int i=0;i<n;i++){ups[i].type=INPUT_KEYBOARD;ups[i].ki.wVk=keys[n-1-i];ups[i].ki.dwFlags=KEYEVENTF_KEYUP;}
        return cu_release_send(ups,(UINT)n,cause,cap);
    }
    if(!strcmp(releaseAction,"type_text")){
        return cu_release_text(text,cause,cap);
    }
    if(!strcmp(releaseAction,"click")||!strcmp(releaseAction,"double_click")||!strcmp(releaseAction,"right_click")||!strcmp(releaseAction,"drag"))
        return cu_release_button(releaseAction,button,cause,cap);
    if(!strcmp(releaseAction,"move")||!strcmp(releaseAction,"scroll")||!strcmp(releaseAction,"activate")||
       !strcmp(releaseAction,"invoke")||!strcmp(releaseAction,"set_value")||!strcmp(releaseAction,"toggle")||
       !strcmp(releaseAction,"select")||!strcmp(releaseAction,"expand")||!strcmp(releaseAction,"collapse")||
       !strcmp(releaseAction,"scroll_into_view")||!strcmp(releaseAction,"focus")||!strcmp(releaseAction,"inspect")||
       !strcmp(releaseAction,"screenshot")||!strcmp(releaseAction,"windows"))return 1;
    cu_input_error(cause,cap,"cleanup_input_unconfirmed");return 0;
}

int cu_input(const char *id,const RECT *expected,const char *action,const char *key,const char *button,int x,int y,int tx,int ty,int dx,int dy,const wchar_t *text,int *possible,char *cause,size_t cap){
    *possible=0;
    if(!strcmp(action,"release_input"))return cu_release_input(NULL,NULL,NULL,NULL,cause,cap);
    CUWindow w={0};if(!cu_validate_window(id,&w)){cu_input_error(cause,cap,"window_stale_or_invalid");return 0;}
    HWND h=(HWND)(uintptr_t)_strtoui64(id,NULL,10);
    if(!strcmp(action,"activate")){if(!cu_foreground(id,h,possible,cause,cap))return 0;return 1;}
    /* Only a pointer action depends on where the window is: a click would land on something else. */
    POINT from={0},to={0};int hasPoint=strcmp(action,"key")&&strcmp(action,"type_text");
    RECT r={0};if(hasPoint&&!cu_check(h,expected,&r)){cu_input_error(cause,cap,"window_geometry_changed");return 0;}
    if(hasPoint&&!cu_screen_point(&r,x,y,&from)){cu_input_error(cause,cap,"coordinate_outside_window");return 0;}
    if(!strcmp(action,"drag")&&!cu_screen_point(&r,tx,ty,&to)){cu_input_error(cause,cap,"destination_outside_window");return 0;}
    if(!cu_foreground(id,h,possible,cause,cap))return 0;
    RECT afterActivation={0};
    if(hasPoint&&!cu_check(h,expected,&afterActivation)){cu_input_error(cause,cap,"window_geometry_changed");return 0;}
    if(!strcmp(action,"key")||!strcmp(action,"type_text")){
        if(cu_modifiers_active()){cu_input_error(cause,cap,"keyboard_modifiers_active");return 0;}
        if(!cu_target_current(id,h)){cu_input_error(cause,cap,"target_foreground_changed");return 0;}
        if(!strcmp(action,"key"))return cu_key(id,h,key,possible,cause,cap);
        return cu_text(id,h,text,possible,cause,cap);
    }
    if(!cu_target_current(id,h)||!SetCursorPos(from.x,from.y)){cu_input_error(cause,cap,"cursor_move_failed");return 0;}*possible=1;
    if(!strcmp(action,"move"))return 1;
    if(!strcmp(action,"click")||!strcmp(action,"double_click")||!strcmp(action,"right_click")){
        const char *which=!strcmp(action,"right_click")?"right":button;DWORD down=cu_button_down(which),up=cu_button_up(which);
        int clicks=!strcmp(action,"double_click")?2:1;
        for(int i=0;i<clicks;i++){INPUT pair[2]={0};pair[0].type=pair[1].type=INPUT_MOUSE;pair[0].mi.dwFlags=down;pair[1].mi.dwFlags=up;*possible=1;int sent=cu_send(id,h,pair,2);if(sent!=2){if(sent==1)cu_mouse_up(up);cu_input_error(cause,cap,"partial_mouse_input");return 0;}}
        return 1;
    }
    if(!strcmp(action,"drag")){
        return cu_drag(id,h,expected,&from,&to,button,possible,cause,cap);
    }
    if(!strcmp(action,"scroll")){
        long vy=dy, hx=dx;if(vy>10)vy=10;if(vy< -10)vy=-10;if(hx>10)hx=10;if(hx< -10)hx=-10;
        if(vy){INPUT in={0};in.type=INPUT_MOUSE;in.mi.dwFlags=MOUSEEVENTF_WHEEL;in.mi.mouseData=(DWORD)(vy*WHEEL_DELTA);*possible=1;if(cu_send(id,h,&in,1)!=1){cu_input_error(cause,cap,"partial_scroll_input");return 0;}}
        if(hx){INPUT in={0};in.type=INPUT_MOUSE;in.mi.dwFlags=MOUSEEVENTF_HWHEEL;in.mi.mouseData=(DWORD)(hx*WHEEL_DELTA);*possible=1;if(cu_send(id,h,&in,1)!=1){cu_input_error(cause,cap,"partial_scroll_input");return 0;}}
        return 1;
    }
    cu_input_error(cause,cap,"unsupported_input_action");return 0;
}
