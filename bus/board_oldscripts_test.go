package bus

import "github.com/redis/go-redis/v9"

// The board's scripts as builds before the broker interface run them, word for
// word: an older agent keeps running them on the same broker, so the tests set
// them beside the Go rules (board_broker_test.go).

var publishRequest = redis.NewScript(`
if redis.call('EXISTS',KEYS[3])==1 then return redis.error_reply('SWAPPING') end
if ARGV[10]~='' then
 local all=redis.call('HGETALL',KEYS[1])
 for i=1,#all,2 do
  local ok,o=pcall(cjson.decode,all[i+1])
  if ok and type(o)=='table' and type(o.request)=='table' and o.request.retro_of==ARGV[10] and (ARGV[11]~='1' or o.state~='done') then
   return redis.error_reply('RETROEXISTS '..all[i]..' '..tostring(o.request.target))
  end
 end
end
if string.sub(ARGV[12],1,5)=='plan:' then
 local all=redis.call('HGETALL',KEYS[1])
 for i=1,#all,2 do
  local ok,o=pcall(cjson.decode,all[i+1])
  if ok and type(o)=='table' and type(o.request)=='table' and o.request.provenance==ARGV[12] and o.state~='done' then
   return redis.error_reply('PLANOPEN '..all[i])
  end
 end
end
local raw=redis.call('HGET',KEYS[1],ARGV[1])
if raw then
 local e=cjson.decode(raw)
 local id='';if e.request then id=e.request.id end
 return redis.error_reply('board task already exists: '..ARGV[1]..' request='..id)
end
local t=redis.call('TIME');local now=t[1]*1000+math.floor(t[2]/1000)
local expires=0;if tonumber(ARGV[6])>0 then expires=now+tonumber(ARGV[6]) end
local id=redis.call('XADD',KEYS[2],'MAXLEN','~',ARGV[7],'*','from',ARGV[2],'target',ARGV[3],'type','directive','ref',ARGV[4],'command',ARGV[5],'task',ARGV[1],'expires_at',expires,'text_complete','yes')
local thread=ARGV[4];if thread=='' then thread=id end
local e={owner=ARGV[3],state='requested',updated=math.floor(now/1000),request={id=id,thread=thread,from=ARGV[2],target=ARGV[3],created_at=now,expires_at=expires,delivery='queued'}}
local prio,by=ARGV[8],ARGV[9]
if prio=='high' or prio=='low' then e.request.priority=prio;e.request.priority_at=now;if by~='' then e.request.priority_by=by end end
if ARGV[10]~='' then e.request.retro_of=ARGV[10] end
if ARGV[12]~='' then e.request.provenance=ARGV[12] end
if ARGV[13]~='' then e.request.reason=ARGV[13] end
if ARGV[14]~='' then e.request.paths=cjson.decode(ARGV[14]);e.request.prefixes=cjson.decode(ARGV[15]) end
redis.call('HSET',KEYS[1],ARGV[1],cjson.encode(e))
return id`)

var requestTransition = redis.NewScript(requestTransitionSrc)

const requestTransitionSrc = `
local function steps_rest(r)
 local open=r.open_steps;if type(open)~='table' then open={} end
 local judged={};local jr=ARGV[12] or ''
 if jr~='' then judged=cjson.decode(jr) end
 if #judged>0 and (tonumber(r.review_n) or 0)~=tonumber(ARGV[13]) then return 'request changed since its steps were judged: run it again' end
 local js={};for _,j in ipairs(judged) do js[j.branch]=true end
 local rest={};for _,s in ipairs(open) do if not js[s.branch] then rest[#rest+1]=s end end
 return rest,judged,open
end
local function steps_apply(r,judged,rest,open)
 local listed={};for _,s in ipairs(open) do listed[s.branch]=true end
 local ms=r.merged_steps;if type(ms)~='table' then ms={} end
 local have={};for _,h in ipairs(ms) do have[h]=true end
 for _,j in ipairs(judged) do
  if listed[j.branch] and not have[j.head] then ms[#ms+1]=j.head;have[j.head]=true end
 end
 if #ms>0 then r.merged_steps=ms end
 if #rest>0 then r.open_steps=rest else r.open_steps=nil end
end
local function branch_owner(b)
 local all=redis.call('HGETALL',KEYS[1])
 for i=1,#all,2 do
  local ok,o=pcall(cjson.decode,all[i+1])
  if ok and type(o)=='table' and type(o.request)=='table' and o.request.target~=ARGV[2] and (o.state=='accepted' or o.state=='review' or o.state=='blocked') and (o.request.work_branch==b or o.request.branch==b) then return o.request.target.."'s request "..all[i] end
 end
 return nil
end
local raw=redis.call('HGET',KEYS[1],ARGV[1]);if not raw then return redis.error_reply('unknown request') end
local e=cjson.decode(raw);local r=e.request
if not r then return redis.error_reply('board task is not a tracked request') end
if (ARGV[16] or '')~='' and r.id~=ARGV[16] then return redis.error_reply('request replaced: '..ARGV[1]..' was sent again meanwhile; read it, then run it again') end
local bysender=false
if r.target~=ARGV[2] then
 if ARGV[3]~='done' or r.from~=ARGV[2] or r.accepted_at then return redis.error_reply('only the target agent may accept/block/complete this request') end
 bysender=true
end
if e.state=='done' then
 if ARGV[3]=='done' then return r.response_id or '' end
 return redis.error_reply('request already completed')
end
local t=redis.call('TIME');local now=t[1]*1000+math.floor(t[2]/1000)
local result=''
if ARGV[3]=='note' then
 if ARGV[11]=='1' then
  if not r.accepted_at then return redis.error_reply('request must be explicitly accepted before completion') end
  if e.state=='blocked' then return redis.error_reply('blocked request: accept to resume before completion') end
 end
 if ARGV[4]=='' then return '' end
 r.reported_at=now;r.report_id=ARGV[4]
 redis.call('HSET',KEYS[1],ARGV[1],cjson.encode(e))
 return ''
end
if ARGV[3]=='branch' then
 if e.state~='accepted' then return redis.error_reply('only an accepted request records a work branch') end
 local owner=branch_owner(ARGV[7])
 if owner then return redis.error_reply('branch '..ARGV[7]..' belongs to '..owner) end
 r.work_branch=ARGV[7];e.updated=math.floor(now/1000)
 redis.call('HSET',KEYS[1],ARGV[1],cjson.encode(e))
 return ''
end
if ARGV[3]=='accept' then
 if not r.accepted_at then
  if r.expires_at and r.expires_at>0 and r.expires_at<=now then return redis.error_reply('request expired; cannot accept (its target or sender closes it: agentbus request done <task> <why>)') end
  if #redis.call('XRANGE',KEYS[2],r.id,r.id)==0 and ARGV[17]~='archived' then return redis.error_reply('request body missing (id '..r.id..'); cannot accept (its target or sender closes it: agentbus request done <task> <why>)') end
  local high=r.priority=='high' and r.priority_by and r.priority_by~=''
  local lim=tonumber(ARGV[8]) or 0
  if lim>0 and not high then
   local held={}
   local all=redis.call('HGETALL',KEYS[1])
   for i=1,#all,2 do
    local ok,o=pcall(cjson.decode,all[i+1])
    if ok and type(o)=='table' and o.state=='accepted' and type(o.request)=='table' and o.request.target==ARGV[2] then held[#held+1]=all[i] end
   end
   if #held>=lim then
    table.sort(held)
    return redis.error_reply('wip limit reached for '..ARGV[2]..' ('..#held..' of '..lim..' accepted: '..table.concat(held,', ')..'): finish one, or mark it review (agentbus request review <task>) or blocked; then accept '..ARGV[1])
   end
  end
  -- claude-bp §5: the coder cap, over the check-gated roles' accepted requests.
  local cap=tonumber(ARGV[14] or '') or 0
  if cap>0 and not high then
   local gated={};local gl=cjson.decode(ARGV[15] or '[]')
   for _,g in ipairs(gl) do gated[g]=true end
   if gated[ARGV[2]] then
    local held={}
    local all=redis.call('HGETALL',KEYS[1])
    for i=1,#all,2 do
     local ok,o=pcall(cjson.decode,all[i+1])
     if not ok or type(o)~='table' then return redis.error_reply('board entry '..all[i]..' unreadable: cannot count the coder cap; repair or drop it (agentbus board drop '..all[i]..'), then accept '..ARGV[1]) end
     if o.state=='accepted' and type(o.request)=='table' and gated[o.request.target] then held[#held+1]=all[i]..' ('..o.request.target..')' end
    end
    if #held>=cap then
     table.sort(held)
     return redis.error_reply('coder cap reached ('..#held..' of '..cap..' accepted by check-gated roles: '..table.concat(held,', ')..'): finish one, or mark it review (agentbus request review <task>) or blocked; then accept '..ARGV[1])
    end
   end
  end
  -- claude-bp §5: declared paths, by literal prefix (one a prefix of the other).
  if type(r.prefixes)=='table' and #r.prefixes>0 then
   local all=redis.call('HGETALL',KEYS[1])
   local hits={}
   for i=1,#all,2 do
    if all[i]~=ARGV[1] then
     local ok,o=pcall(cjson.decode,all[i+1])
     if not ok or type(o)~='table' then return redis.error_reply('board entry '..all[i]..' unreadable: cannot judge '..ARGV[1].."'s paths; repair or drop it (agentbus board drop "..all[i]..'), then accept '..ARGV[1]) end
     if o.state=='accepted' and type(o.request)=='table' and type(o.request.prefixes)=='table' then
      local mine,theirs=r.paths or {},o.request.paths or {}
      for a,p in ipairs(r.prefixes) do
       for c,q in ipairs(o.request.prefixes) do
        if type(p)=='string' and type(q)=='string' and (string.sub(p,1,#q)==q or string.sub(q,1,#p)==p) then
         hits[#hits+1]={all[i],tostring(o.request.target),tostring(mine[a] or p),tostring(theirs[c] or q)}
        end
       end
      end
     end
    end
   end
   if #hits>0 then
    table.sort(hits,function(x,y) if x[1]~=y[1] then return x[1]<y[1] end if x[3]~=y[3] then return x[3]<y[3] end return x[4]<y[4] end)
    local h=hits[1]
    return redis.error_reply('paths overlap '..h[2].."'s accepted request "..h[1]..' ('..h[3]..' against '..h[4]..'): wait for '..h[1]..', or narrow '..ARGV[1].."'s paths")
   end
  end
  r.accepted_at=now
 end
 if ARGV[7]~='' then
  local owner=branch_owner(ARGV[7])
  if owner then return redis.error_reply('branch '..ARGV[7]..' belongs to '..owner) end
  r.work_branch=ARGV[7]
 end
 -- The accepting process (cleaning-up-agents §8.1): from a verified snapshot
 -- only, else none (an unverified resume clears the old one). pid_start is
 -- kept as its digits in a string: cjson prints 14 significant digits, and a
 -- macOS start (µs since the epoch) would come back 1.79e+15.
 r.accepted_by=nil
 local sraw=redis.call('HGET',KEYS[3],ARGV[2])
 if sraw then
  local ok,s=pcall(cjson.decode,sraw)
  local start=string.match(sraw,'"pid_start":(%d+)[,}]') -- whole digits only: a start already printed as a float is not proof
  if ok and type(s)=='table' and tonumber(s.pid) and tonumber(s.pid)>0 and start then
   r.accepted_by={pid=s.pid,pid_start=start,session=s.ident_session}
  end
 end
 e.state='accepted';r.blocked_reason=nil
elseif ARGV[3]=='review' then
 if e.state~='accepted' then return redis.error_reply('only an accepted request goes to review') end
 local rest,judged,open=steps_rest(r)
 if type(rest)=='string' then return redis.error_reply(rest) end
 if #rest>0 and ARGV[7]=='' then
  local s=rest[1].branch
  return redis.error_reply('a step is open on '..s..': name the branch (--branch '..s..' for '..s..' itself)')
 end
 if type(r.parallel)~='table' then
  for _,s in ipairs(rest) do
   if s.branch~=ARGV[7] then return redis.error_reply('step '..s.branch..' of '..ARGV[1]..' is not merged yet: sibling steps run in series (merge-conflicts §3); take another task, or ask '..(r.from or '')..' for agentbus request parallel '..ARGV[1]) end
  end
 end
 steps_apply(r,judged,rest,open)
 e.state='review'
 if ARGV[7]~='' then r.branch=ARGV[7] end
 if ARGV[4]~='' then r.review_note=ARGV[4] end
 r.commit=nil;r.review_base=nil;r.review_more=nil;r.review_n=(tonumber(r.review_n) or 0)+1
 if ARGV[6]~='' then r.commit=ARGV[6] end
 if ARGV[9]~='' then r.review_base=ARGV[9] end
 if ARGV[10]=='1' then r.review_more=true end
 if r.branch then
  local steps=r.open_steps;if type(steps)~='table' then steps={} end
  local kept={}
  for _,s in ipairs(steps) do if s.branch~=r.branch then kept[#kept+1]=s end end
  if ARGV[10]=='1' and ARGV[9]~='' then kept[#kept+1]={branch=r.branch,commit=r.commit} end
  if #kept>0 then r.open_steps=kept else r.open_steps=nil end
 end
elseif ARGV[3]=='block' then
 if e.state~='blocked' or r.blocked_reason~=ARGV[4] then
  redis.call('XADD',KEYS[2],'MAXLEN','~',ARGV[5],'*','from',ARGV[2],'target',r.from,'type','blocked','ref',r.thread,'command',ARGV[4],'task',ARGV[1],'text_complete','yes')
 end
 e.state='blocked';r.blocked_reason=ARGV[4]
else
 if not r.accepted_at then
  local why=''
  if r.expires_at and r.expires_at>0 and r.expires_at<=now then why='expired'
  elseif #redis.call('XRANGE',KEYS[2],r.id,r.id)==0 then
   if (ARGV[17] or '')=='' then return redis.error_reply('request body missing (id '..r.id..'); its archive was not asked') end
   if ARGV[17]=='missing' then why='body missing' end
  end
  if why=='' then return redis.error_reply('request must be explicitly accepted before completion') end
  r.closed_unaccepted=why
 elseif e.state=='blocked' then return redis.error_reply('blocked request: accept to resume before completion') end
 if not bysender then
  local rest,judged,open=steps_rest(r)
  if type(rest)=='string' then return redis.error_reply(rest) end
  if #rest>0 then return redis.error_reply('step '..rest[1].branch..' of '..ARGV[1]..' is not merged yet: done once it merges, or ask '..(r.from or '')..' to abandon it') end
  steps_apply(r,judged,rest,open)
 end
 local to=r.from
 if bysender then to=r.target end
 result=redis.call('XADD',KEYS[2],'MAXLEN','~',ARGV[5],'*','from',ARGV[2],'target',to,'type','reply','ref',r.thread,'command',ARGV[4],'text_complete','yes')
 r.response_id=result;r.responded_at=now;e.state='done'
 if ARGV[6]~='' then r.commit=ARGV[6] end
 if ARGV[7]~='' then r.branch=ARGV[7] end
end
e.updated=math.floor(now/1000)
redis.call('HSET',KEYS[1],ARGV[1],cjson.encode(e))
return result`

var reopenScript = redis.NewScript(`
local raw=redis.call('HGET',KEYS[1],ARGV[1]);if not raw then return redis.error_reply('unknown request') end
local e=cjson.decode(raw);local r=e.request
if type(r)~='table' then return redis.error_reply('board task is not a tracked request') end
if ARGV[5]~='' and r.id~=ARGV[5] then return redis.error_reply('request replaced: '..ARGV[1]..' was sent again meanwhile; read it, then run it again') end
local c=r.closed_on_merge
if e.state~='done' or type(c)~='table' then return redis.error_reply('only a request closed on merge reopens: '..ARGV[1]..' is '..tostring(e.state)) end
if type(r.id)~='string' or (#redis.call('XRANGE',KEYS[2],r.id,r.id)==0 and ARGV[6]~='archived') then return redis.error_reply('request body missing (id '..tostring(r.id)..'); cannot reopen (cmd retention removed it: send the task again)') end
local from=c.from
if from==nil and (c.via==nil or c.via=='branch') then from='review' end
if from~='accepted' and from~='review' then return redis.error_reply('only a request closed on merge reopens: its closed-from state is not recorded') end
local t=redis.call('TIME');local now=t[1]*1000+math.floor(t[2]/1000)
r.reopened={closed_on_merge=c,by=ARGV[2],at=now,reason=ARGV[3]}
if ARGV[4]=='1' then r.reopened.person=true end
r.closed_on_merge=nil;r.responded_at=nil;r.delivered=nil;r.review_base=nil
e.state=from
e.updated=math.floor(now/1000)
redis.call('HSET',KEYS[1],ARGV[1],cjson.encode(e))
return from`)

var boardMutation = redis.NewScript(`
local raw = redis.call('HGET', KEYS[1], ARGV[2])
local e = nil
if raw then e = cjson.decode(raw) end
if e and e.request then return redis.error_reply('tracked request: use request accept/block/done or explicit board drop') end
if ARGV[1] == 'claim' then
 if e and e.state ~= 'done' and e.owner ~= ARGV[3] then
  return redis.error_reply('board: '..ARGV[2]..' owned by '..e.owner..' ('..e.state..')')
 end
 e = e or {}
 e.owner = ARGV[3]; e.state = 'working'; e.branch = ARGV[4]
else
 if not e then return redis.error_reply('board: no task '..ARGV[2]..' (claim it first)') end
 e.state = ARGV[3]
end
e.updated = tonumber(ARGV[5])
return redis.call('HSET', KEYS[1], ARGV[2], cjson.encode(e))`)

var requestPriority = redis.NewScript(requestPrioritySrc)

const requestPrioritySrc = `
local raw=redis.call('HGET',KEYS[1],ARGV[1]);if not raw then return redis.error_reply('unknown request') end
local e=cjson.decode(raw);local r=e.request
if not r then return redis.error_reply('board task is not a tracked request') end
if e.state=='done' then return redis.error_reply('request already completed') end
local cur=r.priority;if cur~='high' and cur~='low' then cur='normal' end
if cur==ARGV[2] then return 0 end
if ARGV[2]=='normal' then
 r.priority=nil;r.priority_by=nil;r.priority_at=nil
else
 local t=redis.call('TIME')
 r.priority=ARGV[2];r.priority_by=ARGV[3];r.priority_at=t[1]*1000+math.floor(t[2]/1000)
end
redis.call('HSET',KEYS[1],ARGV[1],cjson.encode(e))
return 1`

var requestParallel = redis.NewScript(requestStepsWhoLua + requestParallelSrc)

const requestStepsWhoLua = `
local function steps_who(r)
 if ARGV[5]=='1' then return nil end
 if r.from~=ARGV[2] or r.target==ARGV[2] then return 'only the request\'s sender or the person may change its steps (the target never)' end
 return nil
end
`

const requestParallelSrc = `
local raw=redis.call('HGET',KEYS[1],ARGV[1]);if not raw then return redis.error_reply('unknown request') end
local e=cjson.decode(raw);local r=e.request
if type(r)~='table' then return redis.error_reply('board task is not a tracked request') end
local who=steps_who(r);if who then return redis.error_reply(who) end
if e.state=='done' then return redis.error_reply('request already completed') end
if ARGV[4]=='1' then
 if type(r.parallel)~='table' then return 0 end
 r.parallel=nil
else
 local t=redis.call('TIME')
 r.parallel={by=ARGV[2],reason=ARGV[3],at=t[1]*1000+math.floor(t[2]/1000)}
end
redis.call('HSET',KEYS[1],ARGV[1],cjson.encode(e))
return 1`

var requestAbandon = redis.NewScript(requestStepsWhoLua + requestAbandonSrc)

const requestAbandonSrc = `
local raw=redis.call('HGET',KEYS[1],ARGV[1]);if not raw then return redis.error_reply('unknown request') end
local e=cjson.decode(raw);local r=e.request
if type(r)~='table' then return redis.error_reply('board task is not a tracked request') end
local who=steps_who(r);if who then return redis.error_reply(who) end
if e.state=='done' then return redis.error_reply('request already completed') end
local steps=r.open_steps;if type(steps)~='table' then steps={} end
local kept={};local found=nil
for _,s in ipairs(steps) do if s.branch==ARGV[4] then found=s else kept[#kept+1]=s end end
if not found then return redis.error_reply('no such open step on this request') end
if #kept>0 then r.open_steps=kept else r.open_steps=nil end
local t=redis.call('TIME');local now=t[1]*1000+math.floor(t[2]/1000)
local ab=r.abandoned_steps;if type(ab)~='table' then ab={} end
ab[#ab+1]={branch=ARGV[4],head=found.commit,reason=ARGV[3],by=ARGV[2],at=now}
r.abandoned_steps=ab
if r.branch==ARGV[4] then r.branch=nil;r.commit=nil;r.review_more=nil;r.review_base=nil end
if e.state=='review' then e.state='accepted' end
e.updated=math.floor(now/1000)
redis.call('HSET',KEYS[1],ARGV[1],cjson.encode(e))
return found.commit or ''`

var recordDelivered = redis.NewScript(`
for i=6,#ARGV do
 local raw=redis.call('HGET',KEYS[1],ARGV[i])
 if raw then
  local ok,e=pcall(cjson.decode,raw)
  if ok and type(e)=='table' and type(e.request)=='table' and e.request.target==ARGV[1] and (e.state=='accepted' or e.state=='review') then
   local t=redis.call('TIME')
   local d={head=ARGV[3],branch=ARGV[4],base=ARGV[5],at=t[1]*1000+math.floor(t[2]/1000)}
   if tonumber(ARGV[2])>0 then d.pr=tonumber(ARGV[2]) end
   e.request.delivered=d
   redis.call('HSET',KEYS[1],ARGV[i],cjson.encode(e))
   return ARGV[i]..' '..e.state
  end
 end
end
return ''`)

var requestMergedScript = redis.NewScript(auditFencedLua + `
if redis.call('GET',KEYS[1])~=ARGV[1] then return 'not-holder' end
local raw=redis.call('HGET',KEYS[2],ARGV[2]);if not raw then return '' end
local e=cjson.decode(raw);local r=e.request
if type(r)~='table' or e.state~='review' or r.branch~=ARGV[3] or (tonumber(r.review_n) or 0)~=tonumber(ARGV[7]) then return '' end
local t=redis.call('TIME');local now=t[1]*1000+math.floor(t[2]/1000)
local out='closed'
if r.review_more then
 local steps=r.merged_steps
 if type(steps)~='table' then steps={} end
 steps[#steps+1]=ARGV[4]
 r.merged_steps=steps
 r.branch=nil;r.commit=nil;r.review_more=nil;r.review_base=nil
 e.state='accepted'
 out='step'
elseif type(r.open_steps)=='table' and #r.open_steps>0 then
 local steps=r.merged_steps
 if type(steps)~='table' then steps={} end
 steps[#steps+1]=ARGV[4]
 r.merged_steps=steps
 r.branch=nil;r.commit=nil;r.review_base=nil
 e.state='accepted'
 out='open'
else
 r.closed_on_merge={head=ARGV[4],base=ARGV[5],via='branch',from='review'}
 local pr=tonumber(ARGV[44]) or 0
 if pr>0 then r.closed_on_merge.pr=pr end
 r.responded_at=now
 e.state='done'
end
e.updated=math.floor(now/1000)
redis.call('HSET',KEYS[2],ARGV[2],cjson.encode(e))
local detail=ARGV[2]..' '..ARGV[3]..' '..ARGV[4]
if out=='open' then
 local names={}
 for _,s in ipairs(r.open_steps) do names[#names+1]=s.branch end
 detail=detail..' open '..table.concat(names,',')
end
redis.call('XADD',KEYS[3],'MAXLEN','~',ARGV[6],'*','kind','request-merged','agent',r.target or '','term','','by','dispatch','detail',detail)
if out=='closed' then audit_fenced(KEYS[4],8,'') elseif out=='step' then audit_fenced(KEYS[4],20,'') else audit_fenced(KEYS[4],32,'') end
return out`)

var requestDoneMergedScript = redis.NewScript(`
if redis.call('GET',KEYS[1])~=ARGV[1] then return 'not-holder' end
local raw=redis.call('HGET',KEYS[2],ARGV[2]);if not raw then return '' end
local e=cjson.decode(raw);local r=e.request
if type(r)~='table' or e.state~='done' or r.commit~=ARGV[7] or type(r.merged)=='table' or type(r.closed_on_merge)=='table' then return '' end
local t=redis.call('TIME');local now=t[1]*1000+math.floor(t[2]/1000)
r.merged={head=ARGV[3],base=ARGV[4],at=now}
local pr=tonumber(ARGV[5]) or 0
if pr>0 then r.merged.pr=pr end
redis.call('HSET',KEYS[2],ARGV[2],cjson.encode(e))
redis.call('XADD',KEYS[3],'MAXLEN','~',ARGV[6],'*','kind','request-merged','agent',r.target or '','term','','by','dispatch','detail',ARGV[2]..' '..ARGV[3]..' done')
return 'merged'`)

const ownerLua = `
local function same_owner(key,owner,i)
 local sraw=redis.call('HGET',key,owner)
 if ARGV[i]=='1' then return not sraw end
 if not sraw then return false end
 local ok,s=pcall(cjson.decode,sraw)
 if not ok or type(s)~='table' then return false end
 local start=string.match(sraw,'"pid_start":(%d+)[,}]') or '0'
 return tostring(s.pid or 0)==ARGV[i+1] and start==ARGV[i+2] and string.format('%.0f',tonumber(s.ts) or 0)==ARGV[i+3]
end
`

var requestMergedDeliveryScript = redis.NewScript(auditFencedLua + ownerLua + `
if redis.call('GET',KEYS[1])~=ARGV[1] then return 'not-holder' end
local raw=redis.call('HGET',KEYS[2],ARGV[2]);if not raw then return '' end
local e=cjson.decode(raw);local r=e.request
if type(r)~='table' or e.state~=ARGV[3] or r.target~=ARGV[4] or r.review_more then return '' end
local d=r.delivered
if type(d)~='table' or d.head~=ARGV[10] or tostring(tonumber(d.pr) or 0)~=ARGV[9] or d.base~=ARGV[11] then return '' end
if not same_owner(KEYS[5],ARGV[4],5) then return '' end
local t=redis.call('TIME');local now=t[1]*1000+math.floor(t[2]/1000)
local c={head=ARGV[10],base=ARGV[11],via='delivery',owner_gone=true,from=ARGV[3]}
if tonumber(ARGV[9])>0 then c.pr=tonumber(ARGV[9]) end
r.closed_on_merge=c
r.responded_at=now
e.state='done'
e.updated=math.floor(now/1000)
redis.call('HSET',KEYS[2],ARGV[2],cjson.encode(e))
redis.call('XADD',KEYS[3],'MAXLEN','~',ARGV[12],'*','kind','request-merged','agent',ARGV[4],'term','','by','dispatch','detail',ARGV[2]..' delivery '..ARGV[10])
audit_fenced(KEYS[4],13,'')
return 'closed'`)

var requestOrphanedScript = redis.NewScript(ownerLua + `
if redis.call('GET',KEYS[1])~=ARGV[1] then return 'not-holder' end
local raw=redis.call('HGET',KEYS[2],ARGV[2]);if not raw then return '' end
local e=cjson.decode(raw);local r=e.request
if type(r)~='table' or e.state~=ARGV[3] or r.target~=ARGV[4] then return '' end
if not same_owner(KEYS[4],ARGV[4],5) then return '' end
local d=r.delivered
if ARGV[11]=='1' then
 if type(d)=='table' then return '' end
elseif type(d)~='table' or tostring(tonumber(d.pr) or 0)~=ARGV[12] or d.head~=ARGV[13] or d.base~=ARGV[14] then return '' end
local t=redis.call('TIME');local now=t[1]*1000+math.floor(t[2]/1000)
e.state='blocked'
r.blocked_reason='owner lost: '..ARGV[9]
e.updated=math.floor(now/1000)
redis.call('HSET',KEYS[2],ARGV[2],cjson.encode(e))
redis.call('XADD',KEYS[3],'MAXLEN','~',ARGV[10],'*','kind','request-orphaned','agent',ARGV[4],'term','','by','dispatch','detail',ARGV[2]..' '..ARGV[9])
return 'blocked'`)
