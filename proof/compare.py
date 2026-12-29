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
