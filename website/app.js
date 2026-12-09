// A deterministic conversation replay: scrolling changes the transcript, not a video.
// All content is illustrative and local. No provider or Chuck API is contacted.
const $ = selector => document.querySelector(selector);
const clamp = value => Math.max(0, Math.min(1, value));
const between = (progress, start, end) => clamp((progress - start) / (end - start));
const escape = value => String(value).replace(/[&<>"']/g, char => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[char]));
const copy = {
  prompt: 'We need our own error tracker. Capture events, group issues, and show trends. Chuck some agents at it.',
  plan: 'I’d put three agents on it:\nIngest API implementer — event intake and retention.\nDashboard UI implementer — issue list and trends.\nCode reviewer — privacy and failure cases.\nFirst, let’s have a Think Tank challenge the storage design.',
  approve: 'Sounds good. Let them argue it out, then start the pipeline.',
  roomReady: 'The room is ready: a storage architect, an ingest skeptic, and a query perf reviewer. A judge will write the verdict.',
  architect: 'Postgres first, behind an EventStore interface. Daily partitions cover retention. We can move to ClickHouse later if query volume calls for it.',
  skeptic: 'I’d challenge “store everything.” Cap payloads at 64 KB and scrub PII at ingest. Nothing sensitive should reach disk.',
  query: 'And don’t scan raw events for the dashboard. Group by the top five in-app frames and precompute hourly counts for the sparklines.',
  rebuttal: 'Agreed. Postgres now, with hourly rollups and an ingest cap. Keep EventStore as the boundary so a later migration is a swap, not a rewrite.',
  verdict: 'Ship Postgres behind EventStore, with daily partitions. Cap payloads at 64 KB, scrub PII at ingest, group on the top five in-app frames, and use hourly rollups for trends. Revisit ClickHouse when measured volume justifies it.',
  implementation: 'Ingest API is done — 41 tests pass.',
  risky: 'Every event keeps its raw request headers, so debugging is easy.',
  instruction: 'Strip auth headers before storing.',
  review: 'That would persist credentials. Redact Authorization, Cookie, and proxy auth headers before storage. Add a regression test that checks the stored event, not just the response.',
  followup: 'Agreed. I’ll redact at ingest, before the event reaches storage, and add the regression test.',
  resume: 'Continue the header-redaction fix and verify the stored event contains no credentials.',
  resumed: 'Picking up from the same conversation. Redaction now runs before persistence. The regression test covers Authorization and Cookie; all 42 tests pass.',
  deploy: 'The review is complete. I’m ready to deploy the error tracker to staging. May I run the deploy command?',
  deployed: 'Staging deploy complete. The health check passed. Your error tracker is ready to try.'
};
const chapters = [
  {title:"Tell Chuck what you need.", kicker:"The conversation", description:"Start with a feature, a bug, or an idea that still needs some work. Chucky helps turn it into a plan and brings in the agents who can help.", location:'Chucky', moments:[[0,'Start with an error tracker.'],[.23,'Send it. The conversation begins.'],[.39,'Chucky proposes a team, right in the chat.'],[.68,'Give the plan a go-ahead.'],[.86,'The agents get their assignments.']]},
  {title:"Give your ideas someone to argue with.", kicker:"Think Tank", description:"Let agents challenge assumptions, compare approaches, and work through decisions together.\n\nSometimes the best thing an agent can do is tell another agent why its brilliant idea is terrible.", location:'Think Tank / Storage design', moments:[[0,'The storage architect makes the first proposal.'],[.19,'The ingest skeptic pushes back on sensitive data.'],[.38,'The query reviewer challenges the read path.'],[.57,'The architect revises the proposal.'],[.77,'The judge turns the discussion into a decision.']]},
  {title:"Stop being the delivery boy.", kicker:"Pipelines", description:"Planning, implementation, review, fixes. Most of your development process follows a familiar pattern.\n\nSet it up once and let agents handle the handoffs. Step in when a decision actually needs you.", location:'Pipelines / Tracer v1', moments:[[0,'The design verdict becomes the implementation brief.'],[.25,'The implementers work in parallel.'],[.52,'The reviewer checks the result.'],[.78,'The run waits for its final deploy decision.']]},
  {title:"Point at the problem.", kicker:"Annotations", description:"See something wrong? Leave feedback directly on the relevant change. Your agent gets the context and can get back to work.\n\nNo need to write an essay explaining which line you're talking about.", location:'Ingest API implementer', moments:[[0,'The implementer reports back. One sentence stands out.'],[.17,'Select the sentence about raw request headers.'],[.29,'Choose Annotate to attach your direction.'],[.39,'Type the instruction beside the selected quote.'],[.55,'Choose Another agent, then Code reviewer.'],[.65,'Send the annotation with its source context.'],[.77,'Open the reviewer’s conversation. The quote arrives with your instruction.'],[.9,'The reviewer identifies the leak and sends a concrete fix.']]},
  {title:"Use the right agent for the job.", kicker:"Switch models", description:"Claude Code and Codex have different strengths. Use them together, switch models when it makes sense, and keep your options open.\n\nYou don't have to pick one favorite child.", location:'Ingest API implementer', moments:[[0,'A quota limit interrupts the implementation.'],[.2,'Open the Backend menu.'],[.38,'Switch from Claude to Codex.'],[.52,'Send the next instruction in the same conversation.'],[.72,'Codex picks up the fix with the history intact.']]},
  {title:"Your agents don't need you at your desk.", kicker:"On your phone", description:"Start a task, check progress, answer a question, or review work from your phone.\n\nYour agents keep working. You get on with your day.", location:'Paired phone / Error tracker', moments:[[0,'The agent asks for permission to deploy.'],[.28,'The request is available on your paired phone.'],[.52,'Review the command, then approve it.'],[.7,'The agent continues and reports the result.']]}
];
const spaces = [...document.querySelectorAll('[data-space]')];
const navButtons = [...document.querySelectorAll('[data-chapter]')];
const reducedMotion = matchMedia('(prefers-reduced-motion: reduce)');
let complete = reducedMotion.matches;
let current = -1;
let progress = 0;
let scheduled = false;
let lastHTML = '';
let lastRoomSpeaker = '';
const arrivalTimes = new Map();
const arrivalDuration = 240;

function typed(text, value) {
  return escape(text.slice(0, Math.round(text.length * clamp(value)))).replaceAll('\n', '<br>');
}
function message(name, text, value = 1, kind = '', note = '') {
  if (value <= 0) return '';
  return `<article class="message ${kind}" data-message-key="${escape(name+':'+text)}"><div class="message-label"><b>${escape(name)}</b><span>${escape(note || 'just now')}</span></div><div class="message-body">${typed(text, value)}${value < 1 ? '<span class="typing-caret"></span>' : ''}</div></article>`;
}
function event(text) { return `<div class="tool-event"><span>✓</span>${text}</div>`; }
function composer(text = '', value = 1, ready = false) {
  return `<div class="composer"><div class="composer-text">${text ? typed(text,value) + (value < 1 ? '<span class="typing-caret"></span>' : '') : '<span class="placeholder">Add direction to this session…</span>'}</div><div class="composer-footer"><span>@ &nbsp; # &nbsp; · &nbsp; Attach</span><span class="composer-send ${ready ? 'ready' : ''}">Send</span></div></div>`;
}
function agentView({name='Chucky', status='Idle', backend='Claude', model='Claude Opus', messages='', input='', inputProgress=1, ready=false, quota=false, menu=false, targeted=false, sidebar=''}) {
  const tabs = ['Chucky', 'Ingest API implementer', 'Code reviewer'];
  const role = name==='Chucky'?'chucky':name==='Code reviewer'?'reviewer':'implementer';
  return `<div class="agent-view"><div class="agent-tabs">${tabs.map(tab=>`<span class="${tab===name?'selected':''}">${tab}</span>`).join('')}</div><div class="agent-heading"><span class="avatar">${name[0]}</span><div><h3>${name}<span class="status ${status==='Busy'?'busy':''}">● ${status}</span></h3><p>${role} · Error tracker · Normal speed</p></div><div class="context-meter">Context usage <b>34%</b><i></i>67K / 200K tokens</div></div>${quota?'<div class="quota-banner"><b>Quota reached</b> Switch backend to continue this conversation.</div>':''}<div class="runtime"><span class="runtime-label">Runtime</span><span>Backend <b class="runtime-value ${targeted?'targeted':''}">${backend} ⌄</b></span><span>Model <b>${model} ⌄</b></span><span>Effort <b>medium</b></span>${menu?'<div class="model-menu"><div>Claude</div><div class="chosen">Codex &nbsp; ✓</div></div>':''}</div><div class="transcript-tabs"><span class="selected">Transcript</span><span>Files</span></div><div class="messages">${messages}</div>${composer(input,inputProgress,ready)}</div>${sidebar}`;
}
function conversation(p) {
  let messages = message('Chucky','What are we building today?');
  if(p>.23) messages += message('You',copy.prompt,1,'user');
  if(p>.31 && p<.39) messages += '<div class="typing-indicator">Chucky is thinking…</div>';
  messages += message('Chucky',copy.plan,between(p,.39,.65));
  if(p>.82) messages += message('You',copy.approve,1,'user');
  if(p>.86) messages += event('Creating agents · <b>Storage architect</b>, <b>Ingest skeptic</b>, <b>Query perf reviewer</b>');
  messages += message('Chucky',copy.roomReady,between(p,.88,.98));
  const first = p<.23;
  const second = p>=.68 && p<.82;
  return agentView({messages,status:p>.31&&p<.66?'Busy':'Idle',input:first?copy.prompt:second?copy.approve:'',inputProgress:first?between(p,.02,.19):between(p,.68,.79),ready:first?p>.19:second&&p>.79});
}
const roomTurns = [
  {name:'Storage architect',kind:'architect',text:copy.architect,start:.02,end:.17},
  {name:'Ingest skeptic',kind:'skeptic',text:copy.skeptic,start:.21,end:.35},
  {name:'Query perf reviewer',kind:'query',text:copy.query,start:.40,end:.54},
  {name:'Storage architect',kind:'architect',text:copy.rebuttal,start:.59,end:.74},
  {name:'Design · judge',kind:'judge',text:copy.verdict,start:.80,end:.97}
];
function thinkTank(p) {
  const active = [...roomTurns].reverse().find(turn=>p>=turn.start);
  lastRoomSpeaker = active && p < active.end ? active.name : '';
  return `<div class="room"><div class="room-header"><div class="room-title"><h3>Storage design</h3><span>${p>.98?'Synthesis complete':'Think Tank · in progress'}</span></div><div class="room-goal"><b>Room goal</b> Choose storage and query shape for Tracer. Keep ingest fast and make the busiest issues easy to find.</div></div><div class="room-columns"><div class="messages">${roomTurns.map(turn=>message(turn.name,turn.text,between(p,turn.start,turn.end),turn.kind,turn.kind==='judge'?'Final synthesis':'Shared with the room')).join('')}${p>.98?'<div class="room-finish">✓ Participants reached their turn limits. Synthesis complete.</div>':''}</div><aside class="participants"><h4>Participants</h4>${[['Storage architect','Claude · opus'],['Ingest skeptic','Codex · gpt-6.1'],['Query perf reviewer','Codex · gpt-6.1'],['Judge','Claude · opus']].map(([name,model])=>`<div class="participant"><b>${name}</b><span>${model}<br>${name===lastRoomSpeaker||name==='Judge'&&lastRoomSpeaker==='Design · judge'?'● Writing…':'Shared room context'}</span></div>`).join('')}</aside></div></div>`;
}
function pipeline(p) {
  const names = ['Design','Implement','Review','Ship'];
  const owners = ['Think Tank + judge','API + UI implementers','Code reviewer','Tracer lead'];
  const stage = Math.min(3,Math.floor(p*4));
  const texts = ['Design verdict recorded. Postgres behind EventStore, hourly rollups, and a 64 KB ingest cap. Ready for implementation.', 'API and dashboard work are underway. The implementers have the design verdict and their standing instructions.', 'The first implementation is ready. Review the storage boundary, privacy behavior, and the new regression tests.', 'Review in progress. A deploy permission will be requested before staging is changed.'];
  let messages=event(`Stage handoff · <b>${stage===0?'Design brief':names[stage-1]+' → '+names[stage]}</b>`);
  messages+=message(stage===0?'Design · judge':stage===1?'Ingest API implementer':stage===2?'Code reviewer':'Tracer lead',texts[stage],between(p,stage*.25+.015,stage*.25+.19));
  if(stage===1&&p>.44) messages+=event('Ingest API is done — 41 tests pass.');
  return `<div class="pipeline-view"><div class="pipeline-title"><h3>Tracer v1</h3><span>${stage===3?'Waiting for approval':'Run in progress'}</span></div><p class="pipeline-goal">Build a self-hosted error tracker: ingest events, group issues, and show trends.</p><div class="pipeline-meta"><span>TEMPLATE &nbsp; Build a dev tool</span><span>STANDING OWNER &nbsp; Tracer lead</span><span>4 reusable stages</span></div><div class="pipeline-body"><div class="pipeline-stages">${names.map((name,i)=>`<div class="pipeline-step ${i<stage?'done':i===stage?'running':''}"><span class="step-dot">${i<stage?'✓':i===stage?'●':'○'}</span><div><b>${name}</b><small>${owners[i]}</small></div></div>`).join('')}</div><div class="pipeline-stream"><div class="pipeline-owner">${names[stage]} · Stage ${stage+1} of 4</div><div class="messages">${messages}</div></div></div></div>`;
}
function annotation(p) {
  if(p>=.77) {
    let messages=event('Annotation from you · <b>Ingest API implementer, Event 75</b>');
    messages+=`<article class="message user" data-message-key="annotation-received"><div class="message-label"><b>You</b><span>Annotation with source context</span></div><div class="message-body"><blockquote class="annotation-quote">${copy.risky}</blockquote><p>${copy.instruction}</p></div></article>`;
    messages+=message('Code reviewer',copy.review,between(p,.8,.94));
    if(p>.95) messages+=event('Mail to <b>Ingest API implementer</b> · redact before persistence and add a storage regression test.');
    return agentView({name:'Code reviewer',messages,status:p<.94?'Busy':'Idle'});
  }
  let messages=message('Ingest API implementer',copy.implementation,between(p,.01,.1));
  if(p>.1) messages+=`<article class="message" data-message-key="raw-header-report"><div class="message-label"><b>Ingest API implementer</b><span>Event 75</span></div><div class="message-body"><span class="selected-text" style="--selection:${between(p,.17,.26)*100}%">${copy.risky}</span></div></article>`;
  if(p>.26&&p<.33) messages+='<div class="selection-menu">Annotate</div>';
  const sidebar=p>.33?`<aside class="annotation-panel"><h4>Pending annotations <span>1 / 20</span></h4><blockquote class="annotation-quote">${copy.risky}</blockquote><div><span class="field-label">Instruction</span><div class="annotation-input">${typed(copy.instruction,between(p,.39,.53))}${p<.53?'<span class="typing-caret"></span>':''}</div></div><div class="recipient-options"><span>${p>.56?'○':'◉'} Current agent</span><span>${p>.56?'◉':'○'} Another agent</span></div>${p>.56?'<div class="recipient-select">Code reviewer &nbsp; ⌄</div>':''}<div class="checkbox-row">☑ Include in current agent’s transcript</div><div class="annotation-send ${p>.7?'sent':''}">${p>.7?'✓ Annotation sent':'Send annotations'}</div>${p>.7?'<div class="mail-receipt">Quote and instruction delivered to Code reviewer.</div>':''}</aside>`:'';
  return agentView({name:'Ingest API implementer',messages,sidebar});
}
function modelSwitch(p) {
  let messages=message('Code reviewer','Redact auth headers before persistence and test the stored event.',1,'','Mail received');
  messages+=message('Ingest API implementer',copy.followup);
  const switched=p>.41;
  if(p>.69) messages+=message('You',copy.resume,1,'user');
  messages+=message('Ingest API implementer',copy.resumed,between(p,.74,.98),'', 'Codex · same agent');
  return agentView({name:'Ingest API implementer',messages,quota:!switched,backend:switched?'Codex':'Claude',model:switched?'GPT-6.1':'Claude Opus',menu:p>.23&&p<.41,targeted:p>.17&&p<.44,status:p>.74&&p<.98?'Busy':'Idle',input:p>.49&&p<.69?copy.resume:'',inputProgress:between(p,.49,.65),ready:p>.65&&p<.69});
}
function phone(p) {
  const approved=p>.61;
  return `<div class="phone-view"><div class="desktop-notice"><span class="avatar">T</span><h3>${approved?'Back to work.':'Waiting on you.'}</h3><p>${approved?'Your approval reaches the same agent on your Mac. The conversation keeps going.':'Tracer lead has a deploy permission request. Open Chuck on your paired phone to review it.'}</p><div class="mail-receipt">${approved?'✓ Permission approved on paired phone':'Tailscale connected · paired phone only'}</div></div><div class="phone-frame"><div class="phone-status"><span>9:41</span><span class="phone-island"></span><span>▰</span></div><div class="phone-header"><span class="brand"><img src="mark.svg" width="20" height="20" alt="">Chuck</span><span>TAILNET</span></div><div class="phone-content"><div class="phone-agent"><span class="avatar">T</span><b>Tracer lead</b></div><p class="phone-message" ${p>.01?'data-message-key="phone-request"':''}>${typed(copy.deploy,between(p,.01,.25))}</p>${p>.28?`<div class="permission-card"><strong>${approved?'✓ Permission approved':'Permission requested'}</strong><code>./scripts/deploy-staging.sh</code><p>Deploy the error tracker to staging.</p><div class="approve-button">${approved?'Approved':'Allow once'}</div></div>`:''}${p>.72?`<p class="phone-success" data-message-key="phone-result">${typed(copy.deployed,between(p,.72,.98))}</p>`:''}</div><div class="phone-homebar"></div></div></div>`;
}
const renderers=[conversation,thinkTank,pipeline,annotation,modelSwitch,phone];
function pointAt(selector, fraction=.5, offset=0) {
  const target=$(selector);
  if(!target||complete) { $('#demo-pointer').style.display='none'; return; }
  const bounds=target.getBoundingClientRect();
  const shell=$('#app-shell').getBoundingClientRect();
  const pointer=$('#demo-pointer');
  pointer.style.display='block';
  pointer.style.left=`${bounds.left-shell.left+bounds.width*fraction+offset}px`;
  pointer.style.top=`${bounds.top-shell.top+bounds.height*.65}px`;
}
function fadeMessageArrivals(previousKeys, allowNew) {
  const now = document.timeline.currentTime;
  const visibleKeys = new Set();
  $('#demo-screen').querySelectorAll('[data-message-key]').forEach(bubble => {
    const key = bubble.dataset.messageKey;
    visibleKeys.add(key);
    if(allowNew && !previousKeys.has(key)) arrivalTimes.set(key, now);
    const started = arrivalTimes.get(key);
    if(started === undefined || now - started >= arrivalDuration) {
      arrivalTimes.delete(key);
      return;
    }
    // Text streaming replaces the markup. Keep the original arrival time so
    // updating a message never restarts its fade or fades the history again.
    const animation = bubble.animate([{opacity:0}, {opacity:1}], {
      duration:arrivalDuration, easing:'ease-out'
    });
    animation.startTime = started;
  });
  for(const key of arrivalTimes.keys()) if(!visibleKeys.has(key)) arrivalTimes.delete(key);
}
function render() {
  scheduled=false;
  let chapter=0;
  let p=0;
  spaces.forEach((space,index)=>{
    const bounds=space.getBoundingClientRect();
    if(bounds.top<=1) {chapter=index;p=clamp(-bounds.top/bounds.height);}
  });
  const changed=chapter!==current;
  const advancing=!changed && p>=progress;
  if(changed || !advancing || complete || reducedMotion.matches) arrivalTimes.clear();
  current=chapter;
  progress=p;
  const visualP=complete?1:p;
  const info=chapters[chapter];
  if(changed) {
    $('#chapter-title').innerHTML=info.title;
    $('#chapter-kicker').textContent=info.kicker;
    $('#chapter-description').textContent=info.description;
    navButtons.forEach((button,index)=>index===chapter?button.setAttribute('aria-current','step'):button.removeAttribute('aria-current'));
    const selected=navButtons[chapter];
    // Keep the active chapter visible without changing the document's scroll position.
    const nav=$('.chapter-nav');
    nav.scrollLeft=Math.max(0,selected.offsetLeft-nav.offsetLeft-20);
  }
  const momentIndex=info.moments.findLastIndex(([threshold])=>visualP>=threshold);
  const moment=info.moments[momentIndex];
  const momentEnd=info.moments[momentIndex+1]?.[0] ?? 1;
  const momentProgress=between(visualP,moment[0],momentEnd);
  $('#moment-caption').textContent=moment[1];
  $('#moment-progress').style.width=`${momentProgress*100}%`;
  $('.moment-progress').setAttribute('aria-valuenow',String(Math.round(momentProgress*100)));
  $('#moment-count').textContent=`${String(chapter+1).padStart(2,'0')} / 06`;
  $('#app-location').textContent=chapter===3&&visualP>=.77?'Code reviewer':info.location;
  const html=renderers[chapter](visualP);
  if(html!==lastHTML) {
    const previousKeys=new Set([...$('#demo-screen').querySelectorAll('[data-message-key]')].map(bubble=>bubble.dataset.messageKey));
    $('#demo-screen').innerHTML=html;
    lastHTML=html;
    fadeMessageArrivals(previousKeys,advancing && !complete && !reducedMotion.matches);
    $('#demo-screen').querySelectorAll('.messages, .phone-content').forEach(pane=>pane.scrollTop=pane.scrollHeight);
    if(chapter===3&&visualP>.55) {
      const panel=$('.annotation-panel');
      if(panel) panel.scrollTop=panel.scrollHeight;
    }
  }
  $('#demo-screen').dataset.chapter=String(chapter);
  $('#demo-screen').dataset.progress=visualP.toFixed(3);
  if(chapter===0&&(p>.18&&p<.25||p>.78&&p<.83)) pointAt('.composer-send',.5,(1-between(p,p<.3?.18:.78,p<.3?.23:.82))*25);
  else if(chapter===3&&p>.17&&p<.27) pointAt('.selected-text',between(p,.17,.26));
  else if(chapter===3&&p>.27&&p<.33) pointAt('.selection-menu');
  else if(chapter===3&&p>.38&&p<.54) pointAt('.annotation-input',.8);
  else if(chapter===3&&p>.55&&p<.6) pointAt('.recipient-select');
  else if(chapter===3&&p>.63&&p<.72) pointAt('.annotation-send');
  else if(chapter===4&&p>.17&&p<.23) pointAt('.runtime-value');
  else if(chapter===4&&p>.25&&p<.42) pointAt('.model-menu .chosen');
  else if(chapter===4&&p>.65&&p<.7) pointAt('.composer-send');
  else if(chapter===5&&p>.49&&p<.65) pointAt('.approve-button');
  else $('#demo-pointer').style.display='none';
}
function requestRender() { if(!scheduled) {scheduled=true;requestAnimationFrame(render);} }
function jump(chapter,p=0) {
  const space=spaces[chapter];
  const bounds=space.getBoundingClientRect();
  window.scrollTo({top:window.scrollY+bounds.top+bounds.height*p,behavior:'instant'});
  requestRender();
}
navButtons.forEach((button,index)=>button.addEventListener('click',()=>jump(index,.005)));
$('#next-moment').addEventListener('click',()=>{
  const next=chapters[current].moments.find(([threshold])=>threshold>progress+.025);
  if(next) jump(current,Math.min(.99,next[0]+.08));
  else if(current<chapters.length-1) jump(current+1,.005);
  else $('#install').scrollIntoView({behavior:reducedMotion.matches?'instant':'smooth'});
});
$('#previous-moment').addEventListener('click',()=>{
  const previous=[...chapters[current].moments].reverse().find(([threshold])=>threshold<progress-.1);
  if(previous) jump(current,previous[0]+.02);
  else jump(Math.max(0,current-1),.01);
});
function setComplete(value) {
  complete=value;
  if(complete) {
    arrivalTimes.clear();
    $('#demo-screen').getAnimations({subtree:true}).forEach(animation=>animation.cancel());
  }
  $('#motion-toggle').setAttribute('aria-pressed',String(complete));
  $('#motion-toggle').textContent=complete?'Show scroll animation':'Show complete steps';
  requestRender();
}
$('#motion-toggle').addEventListener('click',()=>setComplete(!complete));
reducedMotion.addEventListener('change',event=>setComplete(event.matches));
window.addEventListener('scroll',requestRender,{passive:true});
window.addEventListener('resize',requestRender);
setComplete(complete);

// A linear alternative to the animated presentation, including the entire debate.
const transcript=[
  ['The conversation',[['You',copy.prompt],['Chucky',copy.plan],['You',copy.approve],['Chucky',copy.roomReady]]],
  ['Think Tank',roomTurns.map(turn=>[turn.name,turn.text])],
  ['The pipeline',[['Tracer lead','Design, implement, review, ship. The same goal and standing instructions pass between stages. The run waits for deployment approval.']]],
  ['The annotation',[['Ingest API implementer',copy.implementation+' '+copy.risky],['You → Code reviewer',`Selected quote: “${copy.risky}” Instruction: ${copy.instruction}`],['Code reviewer',copy.review]]],
  ['Switch models',[['Ingest API implementer',copy.followup],['Runtime','Quota reached. Switch Backend from Claude to Codex; retain the transcript.'],['You',copy.resume],['Ingest API implementer · Codex',copy.resumed]]],
  ['On your phone',[['Tracer lead',copy.deploy],['You','Review ./scripts/deploy-staging.sh on your paired phone and choose Allow once.'],['Tracer lead',copy.deployed]]]
];
$('#transcript-content').innerHTML=transcript.map(([title,messages])=>`<h3>${title}</h3>${messages.map(([name,text])=>`<p><b>${escape(name)}</b><br>${escape(text).replaceAll('\n','<br>')}</p>`).join('')}`).join('');
$('#copy-install').addEventListener('click',async()=>{
  try {
    await navigator.clipboard.writeText($('#install-command').textContent.trim());
    $('#copy-status').textContent='Copied. Paste both commands into your terminal.';
    $('#copy-install').textContent='Copied ✓';
  } catch {
    $('#copy-status').textContent='Select the two commands above and copy them manually.';
    const range=document.createRange();
    range.selectNodeContents($('#install-command'));
    const selection=getSelection();
    selection.removeAllRanges();
    selection.addRange(range);
  }
});
