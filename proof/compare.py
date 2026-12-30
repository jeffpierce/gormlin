import sys,json,csv,pathlib
r=pathlib.Path(sys.argv[1]);a,b=[json.loads((r/(s+'.json')).read_text()) for s in ('main','branch')]
def project(o,key=''):
 if isinstance(o,dict):
  for k,v in o.items():yield from project(v,key+'/'+str(k))
 elif isinstance(o,list):
  for i,v in enumerate(o):yield from project(v,key+'/'+str(i))
 else:yield key,json.dumps(o)
x,y=dict(project(a)),dict(project(b));different=0
with (r/'side-by-side.csv').open('w',encoding='utf8',newline='') as f:
 w=csv.writer(f);w.writerow(('path','main','branch'))
 for k in sorted(x.keys()|y.keys()):
  w.writerow((k,x.get(k),y.get(k)));different+=x.get(k)!=y.get(k)
print(len(x),len(y),'fields; differences:',different)
for o in (a,b):
 days=[v for k,v in o.items() if k[0].isdigit()];print('requests',sum(d['totals']['attempts'] for d in days));print('totals', {k:sum(d['totals']['counters'][k] or 0 for d in days) for k in days[0]['totals']['counters']});print('spend sample',o['spend/a0b0'].get('valued_subtotal'))
for o in (a,b):
 print('first/last push and ID',o['read/0']['totals']['attempts'],o['read/59']['totals']['attempts'],o['read/59']['attempts'][0]['provider_request_id'],'plan',o['plan/59'])
if different:
 import collections
 diff=[k for k in x.keys()|y.keys() if x.get(k)!=y.get(k)];print(collections.Counter(k.split('/')[-1] for k in diff).most_common(20))
 for k in sorted(diff)[:8]:print(k,x.get(k),y.get(k))
import collections
for side in ('main','branch'):
 z={}
 for suffix in ('live','restart'):z.update(json.loads((r/(side+'-'+suffix+'.json')).read_text()))
 for k,v in z.items(): print('ROLLOVER',side,k,len(dict(project(v))),v.get('estimated_api_cost'),v['models'])
 for k in ('midnight','restart'):
  l,u=dict(project(z['live'])),dict(project(z[k]))
  d=[i for i in l.keys()|u.keys() if l.get(i)!=u.get(i)]
  print('ROLLOVER DIFFS',side,k,len(d),[(i,l.get(i),u.get(i)) for i in sorted(d)])
print('DIFFS by category',collections.Counter(('window' if '/window_valuation/' in k else k.split('/')[1], k.split('/')[-1] if k.split('/')[-1] not in ('0','1','2','3') else k.split('/')[-2]) for k in x.keys()|y.keys() if x.get(k)!=y.get(k)).most_common(50))
for i in range(20):
 k='ceiling/'+str(i)
 print(k,a[k]['summary']['valued_subtotal'],b[k]['summary']['valued_subtotal'],a[k]['summary']==b[k]['summary'])
