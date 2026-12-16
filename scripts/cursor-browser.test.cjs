const test = require('node:test')
const assert = require('node:assert/strict')
const vm = require('node:vm')
const fs = require('node:fs')
const src = fs.readFileSync(__dirname+'/../internal/cli/cursorbrowser/worker.js','utf8')
function harness(since, status=200) {
  const messages=[], requests=[], settings={enabled:true}
  let badge, click, startup, timer, period
  const chrome={
    runtime:{onStartup:{addListener(fn){startup=fn}},async sendNativeMessage(host,msg){
      messages.push(msg)
      return msg.action==='status'?{status:'ready',since}:{status:'ok',added:1}
    }},
    alarms:{onAlarm:{addListener(fn){timer=fn}},async create(name,v){period=v.periodInMinutes},async clear(){}},
    action:{onClicked:{addListener(fn){click=fn}},async setBadgeText({text}){badge=text},async setTitle(){}},
    storage:{local:{async get(){return {...settings}},async set(v){Object.assign(settings,v)},async remove(k){delete settings[k]}}}
  }
  const now=Date.parse('2026-12-16T12:00:00Z')
  const fetch=async(url,opts)=>{
    if(String(url).endsWith('/usage-summary'))return new Response('',{status:503})
    requests.push({url,opts})
    return new Response('Date,Total Tokens\n',{status,headers:{'Retry-After':'7200'}})
  }
  vm.runInNewContext(src,{Date:class extends Date{static now(){return now}},URL,URLSearchParams,fetch,chrome,AbortSignal,Response})
  return {startup,click,tick:()=>timer({name:'cursor-usage'}),requests,messages,settings,badge:()=>badge,period:()=>period}
}
test('startup extends a single export to the saved overlap without changing its origin',async()=>{
  for(const [hint,expected] of [['2026-09-12','2026-09-12'],['2026-12-16','2026-11-16'],['bad','2026-11-16'],['2019-04-01','2025-12-16']]){
    const h=harness(hint)
    await h.startup()
    assert.equal(h.requests.length,1)
    const {url,opts}=h.requests[0]
    assert.equal(url.origin,'https://cursor.com')
    assert.equal(opts.redirect,'manual')
    assert.equal(+url.searchParams.get('startDate'),Date.parse(expected))
    assert.equal(h.messages.at(-1).action,'sync')
    assert.equal(h.badge(),'✓')
    assert.equal(h.period(),60)
  }
})
test('provider failures do not become successful imports or universal login alerts',async()=>{
  for(const [code,reason] of [[401,'unauthorized'],[403,'forbidden'],[429,'rate_limited'],[503,'network']]){
    const h=harness('',code)
    await h.tick()
    assert.equal(h.messages.at(-1).reason,reason)
    assert.equal(h.messages.at(-1).csv,undefined)
    assert.equal(h.badge()==='IN',code===401)
    if(code===429){await h.tick();assert.equal(h.requests.length,1)}
  }
})
test('a disabled extension does not fetch at startup or on alarm',async()=>{
  const h=harness('')
  h.settings.enabled=false
  await h.startup()
  await h.tick()
  assert.equal(h.requests.length,0)
})
