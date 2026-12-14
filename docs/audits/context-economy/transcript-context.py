import json,os,re,collections,glob,time,statistics as st
files=[f for f in glob.glob(os.path.expanduser('~/.claude/projects/*agent-bus-monitor*/*.jsonl')) if time.time()-os.path.getmtime(f)<7*86400]
R=collections.defaultdict(lambda:collections.defaultdict(list))
for f in files:
    role=collections.Counter(); seen=set(); first=None; ctx=[]; wakes=0; prompts=0; compacts=0; subs=collections.Counter(); reqs_after=[]; cur=0
    for l in open(f,errors='replace'):
        try: d=json.loads(l)
        except: continue
        if d.get('isSidechain'): continue
        if d.get('type')=='system' and d.get('subtype')=='compact_boundary': compacts+=1
        m=d.get('message') or {}; c=m.get('content')
        if d.get('type')=='assistant':
            k=(m.get('id'),d.get('requestId'))
            if k not in seen and m.get('usage'):
                seen.add(k); us=m['usage']; t=us.get('input_tokens',0)+us.get('cache_creation_input_tokens',0)+us.get('cache_read_input_tokens',0)
                if first is None: first=t
                ctx.append(t); cur+=1
            if isinstance(c,list):
                for b in c:
                    if b.get('type')=='tool_use':
                        cmd=(b.get('input') or {}).get('command','') or ''
                        mm=re.search(r'agentbus (?:--project \S+ )?status (\w[\w-]*) ',cmd)
                        if mm: role[mm.group(1)]+=1
                        if 'subscribe' in cmd:
                            subs['drain' if '--drain' in cmd else 'armed']+=1
        elif d.get('type')=='user':
            txt=c if isinstance(c,str) else ' '.join((b.get('text') or '') for b in c if isinstance(b,dict) and b.get('type')=='text') if isinstance(c,list) else ''
            if txt.strip():
                prompts+=1
                if '[agentbus#' in txt[:200]: wakes+=1
    if not ctx: continue
    r=role.most_common(1)[0][0] if role else 'unknown'
    R[r]['first'].append(first); R[r]['ctx']+=ctx; R[r]['wakes'].append(wakes); R[r]['prompts'].append(prompts); R[r]['compacts'].append(compacts); R[r]['drain'].append(subs['drain']); R[r]['armed'].append(subs['armed']); R[r]['max'].append(max(ctx))
print('%-10s %4s %8s %8s %8s %8s %8s %6s %6s %5s %6s %6s'%('role','sess','boot_med','ctx_p50','ctx_p90','ctx_max','requests','wakes','prompt','cmpct','drain','armed'))
for r,v in sorted(R.items(),key=lambda x:-len(x[1]['ctx'])):
    c=sorted(v['ctx']); print('%-10s %4d %8d %8d %8d %8d %8d %6d %6d %5d %6d %6d'%(r,len(v['first']),st.median(v['first']),c[len(c)//2],c[int(len(c)*.9)],c[-1],len(c),sum(v['wakes']),sum(v['prompts']),sum(v['compacts']),sum(v['drain']),sum(v['armed'])))
