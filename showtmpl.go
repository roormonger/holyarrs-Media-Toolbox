package main

// showTmpl is a show's page behind "More": seasons and episodes that fold up,
// each episode's editor read only when it is opened, and one change for many.
const showTmpl = `{{define "show"}}
<style>
.sh-rail{position:sticky;top:0;z-index:5;background:var(--bg,Canvas);padding:8px 0;margin-bottom:8px;display:flex;gap:6px;align-items:center;flex-wrap:wrap;max-height:45vh;overflow-y:auto;border-bottom:1px solid var(--line)}
.sh-rail button{flex:none;min-height:32px;height:32px;padding:0 10px;margin:0;white-space:nowrap}
.sh-rail input[type=search]{flex:1 1 150px;min-height:32px;height:32px;margin:0;padding:0 12px;border:1px solid var(--line);border-radius:var(--r-btn);background:var(--surface-2);color:var(--text);font:400 15px var(--font)}
.sh-rail input[type=search]:focus-visible{outline:none;border-color:var(--accent);box-shadow:0 0 0 3px var(--accent-soft)}
.sh-season,.sh-ep{scroll-margin-top:56px}
.sh-season>summary,.sh-ep>summary{display:flex;gap:10px;align-items:center;cursor:pointer;background:none;padding:2px 0}
.sh-season>summary::after,.sh-ep>summary::after{content:none}
.sh-season>summary:hover,.sh-ep>summary:hover{background:var(--surface-2)}
.sh-season>summary::before,.sh-ep>summary::before{content:"\25B8";flex:none;width:12px;color:var(--muted,GrayText)}
.sh-season[open]>summary::before,.sh-ep[open]>summary::before{content:"\25BE"}
.sh-season input[type=checkbox],.sh-bulk input[type=checkbox]{width:18px;height:18px;appearance:auto;accent-color:var(--fill);background:none;flex:none;margin:0}
.sh-season input[type=checkbox]::after,.sh-bulk input[type=checkbox]::after{content:none}
.sh-ep{border-top:1px solid var(--line);padding:6px 0}
.sh-ep>summary .sh-name{flex:1;min-width:0;overflow-wrap:anywhere}
.sh-ep>summary .sh-name .note{display:block}
.sh-ep .fx{border:0;padding:4px 0 0 22px;margin:0;box-shadow:none;background:none}
.sh-ep .fx .card-head{display:none}
.sh-bulk label{display:flex;gap:8px;align-items:center;font-weight:400;margin:4px 0}
.sh-bulk .fx-how label{display:block}
#sh-progress{margin-top:8px}
.sh-langs{display:flex;flex-wrap:wrap;gap:4px 16px;align-items:center;margin:0 0 8px}
.sh-langs select{width:auto;min-height:34px;margin:0}
</style>
{{$profiles := .Profiles}}{{$langs := .Languages}}
<div class="card sh-bulk">
<div class="card-head"><strong>Bulk Change</strong></div>
<p><span id="sh-count">All {{.Count}} episodes are selected.</span> <button type="button" id="sh-all">Select all</button> <button type="button" id="sh-none">Select none</button></p>
<div class="fx-how">
<label>Audio<select id="sh-audio"><option value="all">Keep every track</option><option value="only">Keep only these languages</option></select></label>
<label>Subtitles<select id="sh-subs"><option value="all">Keep every track</option><option value="only">Keep only these languages</option><option value="none">Remove all</option></select></label>
<label>Video<select id="sh-profile"><option value="0">No transcode (copy as it is)</option>{{range $profiles}}<option value="{{.ID}}">Profile: {{.Name}}</option>{{end}}</select></label>
</div>
{{range $kind := kinds}}<div class="sh-langs" id="sh-{{$kind}}-langs" hidden><span class="note">{{if eq $kind "audio"}}Audio languages, the first one becomes the default:{{else}}Subtitle languages:{{end}}</span>
<label><input type="checkbox" value="eng" checked> English</label>
<select aria-label="Add a language"><option value="">Add a language…</option>{{range $langs}}{{if ne .Code "eng"}}<option value="{{.Code}}">{{.Name}}</option>{{end}}{{end}}</select></div>{{end}}
<label><input type="checkbox" id="sh-unlabelled" checked> Keep tracks that name no language</label>
<label><input type="checkbox" id="sh-commentary"> Remove commentary tracks</label>
<label><input type="checkbox" id="sh-tidy"> Tidy track names</label>
<div class="fx-how"><button type="button" id="sh-peek">Preview</button><button type="button" class="primary" id="sh-apply">Apply to {{.Count}}</button></div>
<div id="sh-sure" class="fx-warn" hidden><p></p><div class="fx-how"><button type="button" class="primary" id="sh-yes">Yes, start</button><button type="button" id="sh-no">Not yet</button></div></div>
<p id="sh-result" role="status" hidden></p>
<p id="sh-progress" hidden><span class="note"></span> <button type="button" id="sh-stop">Cancel the rest</button></p>
</div>

<div class="sh-rail" aria-label="Seasons">
{{range $i, $s := .Seasons}}<button type="button" data-jump="{{$i}}" title="{{$s.Name}}">{{$s.Short}}</button>{{end}}
<input type="search" id="sh-find" placeholder="Find an episode" aria-label="Find an episode">
<button type="button" id="sh-fold">Collapse all</button>
</div>

{{range $i, $s := .Seasons}}<details class="card sh-season" id="sh-season-{{$i}}"{{if eq $i 0}} open{{end}}>
<summary><input type="checkbox" class="sh-group" aria-label="Select {{$s.Name}}" checked> <strong>{{$s.Name}}</strong> <span class="note">{{len $s.Files}} episodes · {{$s.Size}}</span></summary>
{{range $s.Files}}<details class="sh-ep" data-id="{{.ID}}" data-bytes="{{.Bytes}}">
<summary><input type="checkbox" class="sh-pick" value="{{.ID}}" aria-label="Select {{.Name}}"{{if .Why}} disabled{{else}} checked{{end}}>
<span class="sh-name">{{.Name}} <span class="note">{{.Size}}{{if .Why}} · {{.Why}}{{end}}</span><span class="note sh-says"></span></span><span class="chip sh-chip" hidden></span></summary>
<div class="sh-body"></div></details>{{end}}</details>{{end}}
<script>
document.addEventListener('DOMContentLoaded', function () {
  const title = {{.Title}}, keepDays = {{.KeepDays}}
  const $ = (id) => document.getElementById(id)
  const all = FX.all(document, '.sh-ep'), seasons = FX.all(document, '.sh-season')
  const byId = new Map(all.map((ep) => [ep.dataset.id, ep]))
  const pick = (ep) => ep.querySelector('.sh-pick')
  const chosen = () => all.filter((ep) => pick(ep).checked)
  const editors = fxCards(title)
  const say = (text, bad) => { const p = $('sh-result'); p.textContent = text; p.className = bad ? 'error' : ''; p.hidden = !text }
  const size = (n) => n < 1073741824 ? Math.round(n / 1048576) + ' MB' : (n / 1073741824).toFixed(1) + ' GB'
  let busy = false
  function count() {
    const n = chosen().length
    $('sh-count').textContent = n === all.length ? 'All ' + n + ' episodes are selected.' : n + ' of ' + all.length + ' episodes selected.'
    $('sh-apply').textContent = 'Apply to ' + n
    $('sh-apply').disabled = $('sh-peek').disabled = !n || busy
    for (const s of seasons) {
      const eps = FX.all(s, '.sh-pick:not(:disabled)'), on = eps.filter((p) => p.checked).length
      const box = s.querySelector('.sh-group')
      box.checked = !!on && on === eps.length
      box.indeterminate = on > 0 && on < eps.length
    }
  }
  // Anything changed makes an earlier preview or question out of date.
  function stale() {
    $('sh-sure').hidden = true
    say('')
    for (const ep of all) ep.querySelector('.sh-says').textContent = ''
  }

  // The rule, as the plugin reads it.
  function languages(kind) { return FX.all($('sh-' + kind + '-langs'), 'input:checked').map((b) => b.value).join('-') }
  function rule() {
    const audio = $('sh-audio').value === 'only' ? languages('audio') : 'all'
    const subs = $('sh-subs').value === 'only' ? languages('subs') : $('sh-subs').value
    const flags = ($('sh-unlabelled').checked ? 'u' : '') + ($('sh-commentary').checked ? 'c' : '') + ($('sh-tidy').checked ? 't' : '')
    const profile = $('sh-profile').value
    if (!audio || !subs) { say('Tick at least one language.', true); return null }
    if (audio === 'all' && subs === 'all' && !$('sh-commentary').checked && !$('sh-tidy').checked && profile === '0') { say('Choose something to change first.', true); return null }
    return title + '/' + profile + '/' + audio + '/' + subs + '/' + (flags || '0') + '/'
  }
  const lost = () => { busy = false; count(); say("HolyArrs didn't answer. Reload the page and try again.", true) }

  // Preview: the plugin reads as many files as it has time for, then is asked for the rest.
  let todo = [], head = '', found
  function peek() {
    say('Reading ' + found.total + ' episodes: ' + found.done + ' so far…')
    FX.load('peek/' + head + todo.slice(0, 40).join('.') + '.js', lost)
  }
  window.peek = (answer) => {
    if (answer.error) { busy = false; count(); return say(answer.error, true) }
    for (const f of answer.done) {
      const ep = byId.get(f.id)
      if (ep) ep.querySelector('.sh-says').textContent = f.text
      found.done++
      if (f.change) found.change++
    }
    const read = new Set(answer.done.map((f) => f.id))
    todo = todo.filter((id) => !read.has(id))
    if (todo.length && answer.done.length && !window.expired) return peek()
    busy = false
    count()
    say(found.change + ' of ' + found.done + ' would change. The list below says what happens to each.')
  }
  $('sh-peek').addEventListener('click', () => {
    stale()
    head = rule()
    if (!head) return
    todo = chosen().map((ep) => ep.dataset.id)
    found = { total: todo.length, done: 0, change: 0 }
    busy = true
    count()
    peek()
  })

  $('sh-apply').addEventListener('click', () => {
    say('')
    if (!rule()) return
    const eps = chosen(), bytes = eps.reduce((n, ep) => n + Number(ep.dataset.bytes), 0)
    $('sh-sure').querySelector('p').textContent = 'This rewrites up to ' + eps.length + ' files in your Library. ' + (keepDays
      ? 'Each original waits in the trash for ' + keepDays + ' days, so allow up to ' + size(bytes) + ' of extra disk space.'
      : 'The originals are deleted at once, so this cannot be undone.')
    $('sh-sure').hidden = false
  })
  $('sh-no').addEventListener('click', () => { $('sh-sure').hidden = true })
  let queued = 0, left = 0
  function send() {
    say('Adding jobs: ' + queued + ' so far…')
    FX.load('bulk/' + head + todo.slice(0, 100).join('.') + '.js', lost)
  }
  window.bulk = (answer) => {
    if (answer.error) { busy = false; count(); return say(answer.error, true) }
    queued += answer.queued
    left += answer.left.length
    for (const f of answer.left) { const ep = byId.get(f.id); if (ep) ep.querySelector('.sh-says').textContent = f.text }
    todo = todo.slice(100)
    if (todo.length && !window.expired) return send()
    busy = false
    count()
    say(queued + ' jobs added. They carry on if you leave this page.' + (left ? ' ' + left + ' could not be added; the list says why.' : ''))
    editors.follow()
  }
  $('sh-yes').addEventListener('click', () => {
    head = rule()
    if (!head) return
    todo = chosen().map((ep) => ep.dataset.id)
    queued = left = 0
    busy = true
    $('sh-sure').hidden = true
    count()
    send()
  })

  // Where the jobs stand, on the rows.
  function states(jobs) {
    let active = 0, done = 0
    for (const j of jobs) {
      const ep = byId.get(j.key)
      if (!ep) continue
      const chip = ep.querySelector('.sh-chip')
      chip.hidden = false
      chip.className = 'chip sh-chip ' + (j.active ? 'red' : j.state === 'done' ? 'ok' : j.state === 'failed' ? 'fail' : '')
      chip.textContent = j.active ? (j.state === 'queued' ? 'Waiting' : 'Working' + (j.percent > 0 ? ' ' + j.percent + '%' : '')) :
        j.state === 'done' ? 'Saved' : j.state === 'failed' ? 'Failed' : j.state === 'cancelled' ? 'Cancelled' : 'Left as is'
      if (!j.active && j.text) ep.querySelector('.sh-says').textContent = j.text
      if (j.active) active++; else done++
    }
    const p = $('sh-progress')
    p.hidden = !active
    p.querySelector('span').textContent = active + ' still to do, ' + done + ' finished.'
    if (active) editors.follow()
  }
  editors.listen = states
  $('sh-stop').addEventListener('click', () => FX.load('stopedits-' + title + '.js', lost))

  // An episode's editor is read the first time it is opened.
  for (const ep of all) ep.addEventListener('toggle', () => {
    const body = ep.querySelector('.sh-body')
    if (!ep.open || body.dataset.asked) return
    body.dataset.asked = '1'
    body.innerHTML = '<p class="note">Reading the tracks…</p>'
    FX.load('ep/' + title + '/' + ep.dataset.id + '.js', () => { delete body.dataset.asked; body.textContent = "HolyArrs didn't answer. Close this and open it again." })
  })
  window.episode = (answer) => {
    const ep = byId.get(answer.key)
    if (!ep) return
    const body = ep.querySelector('.sh-body')
    if (answer.error) { delete body.dataset.asked; body.textContent = answer.error; return }
    body.innerHTML = answer.html
    editors.wire(body.querySelector('article.fx'))
    FX.load('edits-' + title + '.js')
  }

  document.addEventListener('change', (e) => {
    const t = e.target
    if (t.classList.contains('sh-group')) {
      for (const p of FX.all(t.closest('.sh-season'), '.sh-pick:not(:disabled)')) p.checked = t.checked
    } else if (t.matches('.sh-langs select')) {
      if (t.value) {
        const label = document.createElement('label'), box = document.createElement('input')
        box.type = 'checkbox'; box.value = t.value; box.checked = true
        label.append(box, ' ' + t.selectedOptions[0].text)
        t.before(label)
        t.selectedOptions[0].remove()
        t.value = ''
      }
    } else if (t.id === 'sh-audio' || t.id === 'sh-subs') {
      $(t.id + '-langs').hidden = t.value !== 'only'
    } else if (!t.classList.contains('sh-pick') && !t.closest('.sh-bulk')) return
    stale()
    count()
  })
  $('sh-all').addEventListener('click', () => { for (const ep of all) if (!pick(ep).disabled) pick(ep).checked = true; stale(); count() })
  $('sh-none').addEventListener('click', () => { for (const ep of all) pick(ep).checked = false; stale(); count() })

  // Getting around.
  FX.all(document, '[data-jump]').forEach((b) => b.addEventListener('click', () => {
    const s = $('sh-season-' + b.dataset.jump)
    s.open = !s.open
    s.style.scrollMarginTop = b.parentElement.offsetHeight + 8 + 'px'
    s.scrollIntoView({ block: 'start' })
  }))
  $('sh-fold').addEventListener('click', () => {
    for (const d of seasons.concat(all)) d.open = false
  })
  $('sh-find').addEventListener('input', (e) => {
    const want = e.target.value.trim().toLowerCase()
    for (const s of seasons) {
      let any = false
      for (const ep of FX.all(s, '.sh-ep')) {
        const hit = ep.querySelector('.sh-name').firstChild.textContent.toLowerCase().includes(want)
        ep.hidden = !hit
        any = any || hit
      }
      s.hidden = !any
      if (want && any) s.open = true
    }
  })

  count()
  states({{.Jobs}})

  // Largest files links to one episode.
  const asked = location.hash.match(/^#ep=(\d+)$/), one = asked && byId.get(asked[1])
  if (one) {
    for (const s of seasons) s.open = s.contains(one)
    // Only it is ticked, so Bulk Change doesn't take the whole show by surprise.
    for (const ep of all) pick(ep).checked = ep === one && !pick(one).disabled
    count()
    one.open = true
    one.scrollIntoView({ block: 'start' })
  }
})
</script>{{end}}`
