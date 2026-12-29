import base64, ctypes as c, json, os, pathlib, random, shutil, subprocess as sp, time
from ctypes import wintypes as w
root = pathlib.Path(os.environ['RUNNER_TEMP'])
seed = root / 'lean-seed'
for kind in ['child', 'command']:
    (seed/'jobs'/kind).mkdir(parents=True)
rand = random.Random(813)
def ident(): return rand.randbytes(16).hex()
def text(n): return base64.b64encode(rand.randbytes(768*n)).decode()
def content(s): return {'blocks':[{'type':'text','text':s}]}
def coord(agent): return dict(conversation_id=ident(),standing_agent_id=agent,head_id=ident(),generation=1)
parent = coord('parent-agent')
owner = dict(conversation_id=parent['conversation_id'], standing_agent_id=parent['standing_agent_id'])
stamp = '2026-12-28T23:00:00Z'
def save(kind, uid, body):
    job = dict(id=uid, kind=kind, title='Finished '+kind, owner=owner, state='done', created_at=stamp, updated_at=stamp, body=body)
    (seed/'jobs'/kind/(uid+'.json')).write_text(json.dumps(job,separators=(',',':')),encoding='utf-8')
for i in range(3200):
    origin,op,rid,receipt,cmd,child=ident(),ident(),ident(),ident(),ident(),coord('worker-agent')
    prod=dict(**owner, resource_id=ident(),principal_id='principal',kind='message.dispatch')
    ad=dict(schema_version='gormlin.child.admission.v1',work_origin_id=origin,operation_id=op,command_id=cmd,receipt_id=ident(),producer=prod,producer_revision=1,source=parent,destination=parent,child=child,created_at=stamp)
    answer=content(text(36))
    result=dict(schema_version='gormlin.work.child-result.v1',result_id=rid,receipt_id=receipt,result_sequence=i+1,child_work_origin_id=origin,producer=prod,child=child,parent=parent,source=dict(kind='provider_result',operation_id=op,receipt_id=ident()),outcome='completed',response=answer,final_assistant_content=answer,created_at=stamp)
    if i%5:
        result['response_kept']=dict(conversation_id=child['conversation_id'],operation_id=op,blocks=1,text_blocks=1,bytes=36864)
    pub=dict(schema_version='gormlin.work.child-result-publication.v1',command_id=ident(),receipt_id=ident(),result_id=rid,result_receipt_id=receipt,created_at=stamp,wake=dict(work_origin_id=ident(),destination=parent))
    progress=dict(phase='settled',publication=pub,command=dict(command_id=ident(),parent_work_origin_id=origin,source=parent,destination=parent,input=answer))
    save('child',origin,dict(admission=ad,command=dict(command_id=cmd,title='Finished child',input=content('Assignment')),results=[result],publications=[pub],publication_progress=[progress]))
    uid=ident()
    save('command',uid,dict(record=dict(job_id=uid,job_attempt_id=ident(),owner=dict(machine_id='machine'),producer=dict(**owner,host_id='host'),command=dict(command='echo',argv=['echo',text(32)]),state='terminal',outcome='succeeded',created_at=stamp,updated_at=stamp)))
print('seed: 3200 commands, 3200 children, 3200 results, bytes',sum(p.stat().st_size for p in seed.rglob('*.json')),flush=True)
class Counters(c.Structure):
    _fields_=[('cb',w.DWORD),('PageFaultCount',w.DWORD)]+[(k,c.c_size_t) for k in 'PeakWorkingSetSize WorkingSetSize QuotaPeakPagedPoolUsage QuotaPagedPoolUsage QuotaPeakNonPagedPoolUsage QuotaNonPagedPoolUsage PagefileUsage PeakPagefileUsage PrivateUsage'.split()]
mem=c.WinDLL('psapi',use_last_error=True).GetProcessMemoryInfo
mem.argtypes=[w.HANDLE,c.POINTER(Counters),w.DWORD]
for name in ['main','branch']:
    data=root/('profile-'+name)
    shutil.copytree(seed,data)
    with open(root/(name+'.log'),'wb') as log:
        start=time.monotonic()
        p=sp.Popen([root/name/'gormlin.exe','--data-root',data,'--cpu-profile-threshold-cores=0','--heap-profile-threshold-mib=0'],stdout=log,stderr=sp.STDOUT)
        try:
            try: p.wait(timeout=180)
            except sp.TimeoutExpired: pass
            if p.poll() is not None: raise RuntimeError((name,'host exited early',p.returncode))
            m=Counters(); m.cb=c.sizeof(m)
            if not mem(int(p._handle),c.byref(m),m.cb): raise c.WinError(c.get_last_error())
            print('PROCESS',name,p.pid,'elapsed',round(time.monotonic()-start,3),'peak WS/private bytes',m.PeakWorkingSetSize,m.PeakPagefileUsage,'180s WS/private bytes',m.WorkingSetSize,m.PrivateUsage,flush=True)
        finally:
            if p.poll() is None: sp.run(['taskkill','/PID',str(p.pid),'/T','/F'],stdout=sp.DEVNULL)
    for path in (data/'logs').glob('gormlin*.jsonl'):
        with path.open(encoding='utf-8',errors='replace') as f:
            for line in f:
                if any(msg in line for msg in ('conversation.child.assignments_loaded','jobs index built','conversation.child.start_settlement')): print(name,line[:900].strip())
