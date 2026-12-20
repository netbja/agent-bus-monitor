import json,sys,collections,statistics as st
rows=[json.loads(l) for l in open(sys.argv[1]) if l.strip().startswith('{')]
def body(f):
    return max((f.get(k,'') for k in ('command','full','message','questions','text','body')),key=len,default='')
agg=collections.defaultdict(list)
for r in rows:
    f=r['f']; k=(r['stream'],f.get('type',''))
    agg[k].append(sum(len(str(v).encode()) for v in f.values()))
tot=sum(sum(v) for v in agg.values())
print('entries',len(rows),'bytes',tot)
print('%-10s %-12s %6s %9s %6s %6s %6s %7s'%('stream','type','n','bytes','%','p50','p95','max'))
for k,v in sorted(agg.items(),key=lambda x:-sum(x[1])):
    v.sort(); print('%-10s %-12s %6d %9d %5.1f%% %6d %6d %7d'%(k[0],k[1],len(v),sum(v),100*sum(v)/tot,v[len(v)//2],v[int(len(v)*.95)],v[-1]))
print('\ncmd by from->target (bytes)')
p=collections.Counter(); n=collections.Counter()
for r in rows:
    if r['stream']=='cmd':
        f=r['f']; k=(f.get('from',''),f.get('target',''),f.get('type','')); p[k]+=len(f.get('command','').encode()); n[k]+=1
for k,b in p.most_common(25): print('%-16s %-16s %-10s n=%4d %8d avg %5d'%(*k,n[k],b,b//n[k]))
print('\nbytes addressed to each target (cmd)')
t=collections.Counter(); 
for k,b in p.items(): t[k[1]]+=b
for k,b in t.most_common(12): print('%-16s %8d'%(k,b))
print('\nfields seen per stream')
fs=collections.defaultdict(collections.Counter)
for r in rows:
    for k,v in r['f'].items(): fs[r['stream']][k]+=len(str(v).encode())
for s,c in fs.items(): print(s,dict(c.most_common(8)))
