import json, pathlib, shutil, sys, datetime
root=pathlib.Path(sys.argv[1])
folder=root/'main'/'jobs'/'goal'
folder.mkdir(parents=True)
now=datetime.datetime.now(datetime.timezone.utc)-datetime.timedelta(hours=1)
def encode(obj):return json.dumps(obj,separators=(',',':')).encode()
def uid(n):return f'{n:032x}'
for i in range(1,302):
    g=uid(i);conv=uid(700+i);agent='agent:prime:main'
    t=(now-datetime.timedelta(seconds=(999 if i==1 else i))).isoformat(timespec='seconds').replace('+00:00','Z')
    who=dict(conversation_id=conv,standing_agent_id=agent)
    original=dict(**who,head_id=uid(1000+i),generation=1)
    target=dict(principal_id='proof',standing_agent_id=agent,original=original,current=original)
    spec=dict(objective=f'Synthetic finished goal {i}',target=target,completion_criteria=['ship'],constraints=[],permissions=[])
    receipt=uid(4000+i)
    def emit(kind,idx,row):f.write(encode(dict(l=kind,i=idx,r=row))+b'\n')
    with (folder/(g+'.history')).open('wb') as f:
        for k,state in enumerate(['active','completed']):
            emit('specs',k,dict(revision=k+1,state=state,created_at=t,spec=spec))
            emit('receipts',k,dict(receipt_id=uid(2000+i) if not k else receipt,command_id=uid(5000+2*i+k),goal_id=g,revision=k+1,state=state,action=['create','complete'][k],actor='operator',created_at=t))
        d=uid(710000+i);item=uid(720000+i)
        emit("decisions",0,dict(decision_id=d,goal_id=g,goal_revision=1,boundary_operation_id=uid(730000+i),outcome="continuation_ready",admission=dict(goal_id=g,decision_id=d,goal_revision=1,inbox_item_id=item,operation_id=uid(740000+i),receipt_id=uid(750000+i))))
        attempts=[];ids=[]
        count=23100 if i==1 else 160
        for j in range(count):
            n=i*100000+j
            m=dict(attempt_id=uid(n),goal_revision=1,work_role='primary')
            emit('memberships',j,dict(**m,linked_at=t))
            ids.append(m['attempt_id'])
            attempts.append(dict(membership=m,operation_id=uid(100000000+n),trace_id=uid(200000000+n),dispatch_ordinal=1,effect_at=t,dispatched_at=t,finished_at=t,evidence_count=2,first_evidence_id=uid(300000000+n),latest_evidence_id=uid(400000000+n),last_observation_id=uid(500000000+n),last_observed_at=t,usage_evidence_class='provider',reason='synthetic request',vendor_id='example',account_id=uid(12345),route_id=uid(12346),route_generation=1,model_id='model',billing_lane_id='example-lane',intended_class='chat',outcome='completed',no_effect_qualified=False,coverage='complete',counters=dict(input_tokens=700,output_tokens=300,total_tokens=1000),valuations=[]))
        totals=dict(input_tokens=700*count,output_tokens=300*count,total_tokens=1000*count)
        a=dict(observed_at=t,goal_revision=2,counters=totals,coverage='complete',attempts=attempts,role_totals=[],breakdowns=[dict(work_role='primary',attempt_ids=ids,counters=totals,coverage='complete')],spend=[],unallocated_attempt_ids=[])
        for k in range(26 if i==1 else 1):
            emit('accounting',k,dict(snapshot_id=uid(70000+i*100+k),goal_id=g,completion_receipt_id=receipt,goal_revision=2,evidence_fingerprint=f'proof-{i}-{k}',state='settled',created_at=t,accounting=a))
        size=f.tell()
    body=dict(principal_id='proof',standing_agent_id=agent,original_target=original,spec=spec,state='completed',history_bytes=size)
    (folder/(g+'.json')).write_bytes(encode(dict(id=g,kind='goal',title=spec['objective'],state='done',owner=who,created_at=t,updated_at=t,body=body)))
files=list(folder.glob('*.history'))
print('finished goals:',len(files),'largest bytes:',max(p.stat().st_size for p in files),'all bytes:',sum(p.stat().st_size for p in files))
for p in (root/"old"/"jobs"/"goal").glob("*.*"):
    if p.suffix in (".json",".history"):
        print("main fixture",p.name,p.stat().st_size)
        shutil.copyfile(p,folder/p.name)
shutil.copytree(root/'main',root/'branch')
