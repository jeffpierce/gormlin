from pathlib import Path
import json,datetime as dt,sys,shutil
root=Path(sys.argv[1]); folder=root/'seed'/'usage';folder.mkdir(parents=True)
end=dt.datetime.now(dt.timezone.utc).replace(hour=0,minute=0,second=0,microsecond=0)+dt.timedelta(days=1)
(root/'date').write_text(end.date().isoformat());months={}
def iso(t):return t.isoformat().replace('+00:00','Z')
today=end-dt.timedelta(days=1)
base=(today.replace(day=1)-dt.timedelta(days=1)).replace(day=1)
for name in ["empty","today","main-empty","branch-empty","midnight-main","midnight-branch"]:(root/name/"usage").mkdir(parents=True)
sample=(root/"today"/"usage"/(iso(today)[:7]+".jsonl")).open("wb")
for i in range(192000):
 a=i%4;b=i%5
 start=base+dt.timedelta(seconds=1+i*((today-base).total_seconds()-600)/187000) if i<187000 else today+dt.timedelta(milliseconds=i-187000)
 if a==1 and b==1:a=2
 if 173000<=i<187000:
  a=b=1
  # 14,000 in the month. Reverse ID vs file order at the price cutoff.
  start=today-dt.timedelta(days=1)+dt.timedelta(seconds=(i-173000)*4)
  if 176980<=i<177010:start=today-dt.timedelta(days=1)+dt.timedelta(seconds=15920)
 sent=start+dt.timedelta(milliseconds=250);finish=start+dt.timedelta(seconds=(460 if i%1000==999 else 1+i%8))
 s=iso(start);f=iso(finish);d=iso(sent);k=f[:7]
 if k not in months:months[k]=(folder/(k+'.jsonl')).open('wb')
 x,y=1400+i%743,50+i%371
 c=dict(input_tokens=x,output_tokens=y,cache_read_tokens=i%89,cache_write_tokens=i%127,reasoning_tokens=i%33,total_tokens=x+y)
 if i%97==0:c['output_tokens']=None;c['total_tokens']=None
 row=dict(kind='request',time=f,attempt=f'{i+1:032x}',operation=f'{i//5+1:032x}',conversation=f'conversation-{i//5%40}',agent=f'agent-{i//5%7}',generation=i//200+1,dispatch_ordinal=i%5+1,account=f'a{a}',account_label=f'account {a}',vendor='openai',route=f'r{a}',route_generation=1,route_type='openai',binding=f'b{b}',model=f'model-{b}',mode='ordinary',lane=f'lane-{a}',**{'class':'metered-api' if a!=3 else 'subscription'},outcome='completed',coverage='partial' if i%97==0 else 'complete',admitted=s,effect=s,dispatched=d,finished=f,**c,observation=dict(scope='request_cumulative',source='openai.responses.usage',observed_service_tier='standard',observed_at=f,complete=i%97!=0,counters=c,evidence_class='reported'))
 if i%101 and i%97:row['cost']=dict(amount=f'0.{1+i%999999:06}',currency='USD' if i%37 or a==0 else 'EUR',coverage='partial' if i%67==0 else 'complete')
 if i%103==1 and i%97:row['host_estimate']=dict(reason='not_reported',input_tokens=x,output_tokens=y);row['coverage']='estimated';del row['observation']
 if 173000<=i<187000:
  j=186999-i
  row['attempt']=f'busy-{j:05}'
  row['operation']=f'busy-operation-{j:05}'
  row['conversation']='yesterday'
  row['generation']=i
  row['dispatch_ordinal']=1
  row['cost']=dict(amount=f'0.{i:06}',currency='USD',coverage='partial' if i%67==0 else 'complete')
  if j==0:
   row['observation']=dict(scope='request_cumulative',source='openai.responses.usage',observed_service_tier='standard',observed_at=f,complete=True,counters=c,evidence_class='reported')
   row.pop('host_estimate',None)
 line=json.dumps(row,separators=(",",":")).encode()+bytes([10])
 months[k].write(line)
 if i>=187000:sample.write(line)
sample.close()
for f in months.values():f.close()
print('months',list(months),'bytes',sum(p.stat().st_size for p in folder.iterdir()))
for side in ('main','branch'):shutil.copytree(root/'seed',root/side)
