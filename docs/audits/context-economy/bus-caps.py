import json,sys,collections,re
rows=[json.loads(l) for l in open(sys.argv[1]) if l.strip().startswith('{')]
def over(sel,field,cap):
    v=[len(r['f'].get(field,'').encode()) for r in rows if sel(r)]
    o=[x for x in v if x>cap]
    return '%d of %d over %d B (%.0f%%), bytes above the cap %d of %d (%.0f%%)'%(len(o),len(v),cap,100*len(o)/len(v),sum(x-cap for x in o),sum(v),100*sum(x-cap for x in o)/sum(v))
print('challenge',over(lambda r:r['stream']=='cmd' and r['f'].get('type')=='challenge','command',4096))
print('verdict cmd',over(lambda r:r['stream']=='cmd' and r['f'].get('type')=='verdict','command',2048))
print('verdict ledger',over(lambda r:r['stream']=='verdicts','full',2048))
print('report full',over(lambda r:r['stream']=='report','full',1024))
print('directive',over(lambda r:r['stream']=='cmd' and r['f'].get('type')=='directive','command',1024))
ch=[r for r in rows if r['stream']=='cmd' and r['f'].get('type')=='challenge']
print('sample:',ch[-1]['f']['command'][:260].replace('\n','\\n'))
# identical bodies sent to several reviewers
b=collections.defaultdict(list)
for r in ch: b[r['f']['command']].append(r['f']['target'])
dup=sum(len(k.encode())*(len(v)-1) for k,v in b.items() if len(v)>1)
print('challenge bodies: distinct',len(b),'of',len(ch),'; bytes that are an exact copy sent to another reviewer',dup)
# rounds per subject from verdict ledger
subj=collections.defaultdict(set); vb=collections.Counter()
for r in rows:
    if r['stream']=='verdicts':
        f=r['f']; subj[f.get('subject','')].add(f.get('head','')); vb[f.get('subject','')]+=len(f.get('full','').encode())
n=len(subj); multi=[s for s,h in subj.items() if len(h)>1]
print('subjects',n,'with >1 head',len(multi),'ledger bytes on those',sum(vb[s] for s in multi),'of',sum(vb.values()))
import statistics
print('heads per subject: median',statistics.median(len(h) for h in subj.values()),'max',max(len(h) for h in subj.values()))
print('verdict kinds',collections.Counter(r['f'].get('verdict',r['f'].get('decision','?')) for r in rows if r['stream']=='verdicts').most_common(5))
