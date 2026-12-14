import json,sys,os,re,collections,glob,time
files=[f for f in glob.glob(os.path.expanduser('~/.claude/projects/*agent-bus-monitor*/*.jsonl')) if time.time()-os.path.getmtime(f)<7*86400]
tool=collections.Counter(); tooln=collections.Counter()
role_tool=collections.defaultdict(collections.Counter)
role_use=collections.defaultdict(lambda:collections.Counter())
big=[]
def cls(name,inp):
    if name!='Bash': return name
    c=inp.get('command','')
    c=re.sub(r'^(cd [^;&]+(&&|;)\s*)+','',c.strip())
    c=re.sub(r'^(export [^;&]+(&&|;)\s*)+','',c)
    c=re.sub(r'^([A-Z_]+=\S+\s+)+','',c)
    w=c.split()
    if not w: return 'Bash:?'
    if w[0]=='agentbus':
        w2=[x for x in w[1:] if not x.startswith('-') and x not in('agent-bus-monitor',)]
        if w2[:2]==['run','--cap'] or (w2 and w2[0]=='run'): 
            return 'Bash:agentbus run '+('go test' if 'test' in w else 'other')
        return 'Bash:agentbus '+(w2[0] if w2 else '?')
    if w[0] in('git','go','gh'): return 'Bash:'+' '.join(w[:2])
    return 'Bash:'+w[0]
for f in files:
    uses={}; role=collections.Counter(); seen=set(); u=collections.Counter(); per=collections.Counter(); pern=collections.Counter()
    try:
      for l in open(f,errors='replace'):
        try: d=json.loads(l)
        except: continue
        if d.get('isSidechain'): continue
        m=d.get('message') or {}
        c=m.get('content')
        if d.get('type')=='assistant':
            k=(m.get('id'),d.get('requestId'))
            if k not in seen:
                seen.add(k); us=m.get('usage') or {}
                u['in']+=us.get('input_tokens',0); u['cw']+=us.get('cache_creation_input_tokens',0); u['cr']+=us.get('cache_read_input_tokens',0); u['out']+=us.get('output_tokens',0); u['n']+=1
            if isinstance(c,list):
                for b in c:
                    if b.get('type')=='tool_use':
                        k=cls(b['name'],b.get('input') or {}); uses[b['id']]=k
                        mm=re.search(r'agentbus (?:--project \S+ )?status (\w[\w-]*) ',(b.get('input') or {}).get('command','') or '')
                        if mm: role[mm.group(1)]+=1
        elif d.get('type')=='user' and isinstance(c,list):
            for b in c:
                if b.get('type')=='tool_result':
                    cc=b.get('content'); n=len(cc.encode()) if isinstance(cc,str) else sum(len((x.get('text') or '').encode()) for x in cc if isinstance(x,dict)) if isinstance(cc,list) else 0
                    k=uses.get(b.get('tool_use_id'),'?'); per[k]+=n; pern[k]+=1
    except Exception as e: continue
    r=role.most_common(1)[0][0] if role else 'unknown'
    for k,v in per.items(): tool[k]+=v; tooln[k]+=pern[k]; role_tool[r][k]+=v
    for k,v in u.items(): role_use[r][k]+=v
    role_use[r]['sessions']+=1
print('files',len(files))
print('\nUSAGE per role (7d, main thread): sessions requests in cache_write cache_read out | cache_read/request')
for r,u in sorted(role_use.items(),key=lambda x:-x[1]['cr']):
    print('%-16s %3d %6d %9d %10d %12d %9d | %7d'%(r,u['sessions'],u['n'],u['in'],u['cw'],u['cr'],u['out'],u['cr']//max(u['n'],1)))
T=sum(tool.values()); print('\nTOOL RESULT bytes by class, total',T)
for k,v in tool.most_common(30): print('%-34s n=%6d %10d %5.1f%% avg %6d'%(k,tooln[k],v,100*v/T,v//max(tooln[k],1)))
print('\nper role top 6')
for r,c in sorted(role_tool.items(),key=lambda x:-sum(x[1].values())):
    t=sum(c.values()); print(r,t,' | '.join('%s %d%%'%(k,100*v//t) for k,v in c.most_common(6)))
