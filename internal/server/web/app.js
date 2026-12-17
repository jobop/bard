'use strict'
const $ = id => document.getElementById(id)
function el(tag, text, cls) {
  const x = document.createElement(tag)
  if (text != null) x.textContent = text
  if (cls) x.className = cls
  return x
}
let data, selected, paused = false, busy = false, disconnected = false
const locationNames = {http:'归档', daemon:'源节点', observed:'仅观测'}
function alias(id) {
  return id.replace(/(\/otel-)([a-f0-9]{8})[a-f0-9]{18}([a-f0-9]{6})$/, '$1$2…$3')
}
function card(id, kind, target) {
  const m = data.sessions[id]
  const x = el('div', null, 'card' + (target ? ' target' : ''))
  x.title = id
  x.append(el('small', kind), el('strong', alias(id)), el('small', (m?.harness || '—') + (m?.readable ? ' · 可读' : ' · 不可读')))
  return x
}
function diagram(key, call) {
  const flow = $('flow'), detail = $('detail')
  window.onresize = null
  flow.replaceChildren()
  detail.replaceChildren()
  if (!call) {
    flow.append(el('p', '暂无匹配的调用', 'empty'))
    return
  }
  const links = []
  if (call.caller) links.push([call.caller,'派工方'])
  for (const id of call.prior || []) links.push([id,'先前交付'])
  for (const id of call.sources || []) links.push([id,'显式来源'])
  const grid = el('div', null, 'diagram')
  const count = Math.max(1,links.length)
  links.forEach(([id,kind],i) => {
    const source = card(id,kind,false)
    source.style.gridArea = (i+1) + ' / 1'
    source.style.margin = '6px 0'
    grid.append(source)
  })
  const target = card(call.callee,'本次调用',true)
  target.style.gridArea = '1 / 3 / span ' + count
  grid.append(target)
  const svg = document.createElementNS('http://www.w3.org/2000/svg','svg')
  svg.style.gridArea = '1 / 2 / span ' + count
  svg.style.width = '100%'
  svg.style.height = '100%'
  svg.style.minHeight = '0'
  grid.append(svg)
  flow.append(grid)
  function draw() {
    const rect = svg.getBoundingClientRect()
    svg.replaceChildren()
    const x = rect.width - 6, y = rect.height / 2
    links.forEach(([,kind],i) => {
      const box = grid.children[i].getBoundingClientRect()
      const start = box.top + box.height / 2 - rect.top
      const line = document.createElementNS(svg.namespaceURI,'path')
      const color = kind==='派工方' ? '#4774bc' : '#007968'
      line.setAttribute('d','M0 '+start+' C'+x*.55+' '+start+' '+x*.45+' '+y+' '+x+' '+y)
      line.setAttribute('fill','none')
      line.setAttribute('stroke',color)
      line.setAttribute('stroke-width','2')
      if (kind!=='派工方') line.setAttribute('stroke-dasharray','6 4')
      const arrow = document.createElementNS(svg.namespaceURI,'path')
      arrow.setAttribute('d','M'+(x-2)+' '+(y-4)+' l8 4 -8 4Z')
      arrow.setAttribute('fill',color)
      svg.append(line,arrow)
    })
  }
  draw()
  window.onresize = draw
  const [trace,span] = key.split('/')
  const expires = call.expires_at ? new Date(call.expires_at * 1000).toLocaleString('zh-CN',{hour12:false}) : '无时间记录'
  for (const [k,v] of [['Trace ID',trace],['Span ID',span],['移出拓扑',expires]]) detail.append(el('span',k),el('code',v))
}
function render() {
  if (!data) return
  const q = $('search').value.trim().toLowerCase()
  const sessions = Object.entries(data.sessions).sort(([a],[b])=>a.localeCompare(b))
  const calls = Object.entries(data.calls || {}).sort(([a],[b])=>a.localeCompare(b))
  const matches = calls.filter(([k,c])=>[k,c.caller,c.callee,...(c.prior||[]),...(c.sources||[])].join(' ').toLowerCase().includes(q))
  $('namespace').textContent = data.namespace+' / '+data.node
  $('calls').textContent = calls.length
  $('sessions').textContent = sessions.length
  $('readable').textContent = sessions.filter(([,m])=>m.readable).length
  $('restored').textContent = new Set(sessions.filter(([,m])=>m.recovered).map(([id])=>id.split('/')[0])).size
  $('count').textContent = matches.length+' / '+calls.length
  if (!matches.some(([k])=>k===selected)) selected = matches[0]?.[0]
  const list = $('list'), top = list.scrollTop
  list.replaceChildren()
  for (const [k,c] of matches) {
    const b = el('button')
    b.setAttribute('aria-pressed',String(k===selected))
    b.title = c.callee
    b.append(el('strong',alias(c.callee)),el('code',k.slice(0,8)+'… / '+k.split('/')[1]))
    b.onclick = () => {selected=k; render(); list.querySelector('[aria-pressed=true]').focus({preventScroll:true})}
    list.append(b)
  }
  list.scrollTop = top
  if (!matches.length) list.append(el('p',q ? '无搜索结果' : '等待派工或来源事件', 'empty'))
  diagram(selected,data.calls?.[selected])
  const rows = $('rows')
  rows.replaceChildren()
  const show = new Set(matches.flatMap(([,c])=>[c.caller,c.callee,...(c.prior||[]),...(c.sources||[])]))
  for (const [id,m] of sessions) {
    if (!show.has(id) && !id.toLowerCase().includes(q)) continue
    const row = el('tr')
    const state = el('td')
    if (m.recovered) state.append(el('span','已从本地恢复','tag'))
    else state.textContent = '—'
    row.append(el('td',id),el('td',m.harness),el('td',locationNames[m.location]||'—'),el('td',m.readable?'可读':'不可读'),state)
    rows.append(row)
  }
  if (!rows.children.length) {
    const cell = el('td','暂无匹配会话','empty')
    cell.colSpan = 5
    const row = el('tr'); row.append(cell); rows.append(row)
  }
}
async function refresh() {
  if (busy) return
  busy = true
  const label = $('status')
  try {
    const url = new URL('data', location.href)
    const node = new URLSearchParams(location.search).get('node')
    if (node) url.searchParams.set('node',node)
    if (data && !disconnected) url.searchParams.set('since',data.version)
    const res = await fetch(url,{cache:'no-store',signal:AbortSignal.timeout(5000)})
    if (!res.ok) throw Error(res.status)
    const fresh = await res.json()
    if (fresh.unchanged) data.now = fresh.now
    else {
      data = fresh
      render()
    }
    label.textContent = (paused?'已暂停':fresh.degraded?'本地目录 · 数据库同步中断':disconnected?'已重新连接':'● 已连接')+' · '+new Date(data.now*1000).toLocaleTimeString('zh-CN',{hour12:false})
    label.className = fresh.degraded?'warn':''
    disconnected = false
  } catch {
    disconnected = true
    label.textContent = '连接中断 · '+(data?'保留上次快照':'等待连接')
    label.className = 'warn'
  } finally { busy = false }
}
$('search').oninput = render
$('reload').onclick = refresh
$('pause').onclick = () => {
  paused = !paused
  $('pause').textContent = paused?'继续刷新':'暂停刷新'
  if (!paused) refresh()
  else $('status').textContent = '已暂停刷新'
}
refresh()
setInterval(()=>{if (!paused && !document.hidden) refresh()},3000)
