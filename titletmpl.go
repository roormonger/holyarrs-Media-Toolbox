package main

// fxShared is the track editor's script, used by both pages that have one.
const fxShared = `{{define "fxjs"}}<script>
const FX = (() => {
  const all = (el, sel) => [...el.querySelectorAll(sel)]
  const rows = (card, kind) => all(card, 'tbody.' + kind + ' tr')
  const kept = (tr) => tr.querySelector('.fx-keep').checked
  const b64 = (text) => btoa(String.fromCharCode(...new TextEncoder().encode(text))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
  const nameBox = (tr) => tr.querySelector('.fx-name')
  // The rows with a tidy name on offer for the language they show now.
  const offered = (card) => all(card, 'tr[data-tidy]').filter((tr) => !nameBox(tr).disabled &&
    (tr.querySelector('.fx-lang').value || tr.dataset.has) === tr.dataset.tidylang)
  const tidied = (card) => all(card, 'tr[data-tidy]').filter((tr) => nameBox(tr).value === tr.dataset.tidy)
  function label(card) {
    const b = card.querySelector('.fx-tidy')
    if (b) b.textContent = tidied(card).length ? 'Undo tidy' : 'Tidy names'
  }
  function item(tr) {
    const forced = tr.querySelector('.fx-forced'), lang = tr.querySelector('.fx-lang').value, name = tr.querySelector('.fx-name').value.trim()
    return tr.dataset.sel + (tr.querySelector('.fx-def').checked ? 'd' : '') + (forced && forced.checked ? 'f' : '') +
      (lang ? ':' + lang : '') + (name !== tr.dataset.old.trim() ? '~' + b64(name) : '')
  }
  // A name typed over changes what the button would do.
  for (const kind of ['input', 'change']) document.addEventListener(kind, (e) => { const card = e.target.closest('article.fx'); if (card) label(card) })
  const words = (card, sel) => {
    const tr = card.querySelector('tr[data-sel="' + sel + '"]')
    const lang = tr.querySelector('.fx-lang').selectedOptions[0].text
    return (lang === 'not set' ? 'unlabelled' : lang) + ' ' + tr.cells[3].textContent + (sel[0] === 's' ? ' subtitle' : ' audio')
  }
  // Where the chosen profile and the ticks disagree. Answers whether the
  // profile can't be used with these ticks at all.
  function warn(card) {
    const box = card.querySelector('.fx-warn'), id = card.querySelector('.fx-profile').value
    const e = id !== '0' && JSON.parse(card.dataset.effects || '{}')[id]
    const lines = []
    let stop = false
    if (e) {
      const ticked = rows(card, 'fx-audio').concat(rows(card, 'fx-subs')).filter(kept).map((tr) => tr.dataset.sel)
      const lost = (e.mp4 || []).filter((s) => ticked.includes(s))
      if (lost.length) {
        stop = true
        lines.push("Profile " + e.name + " makes an MP4 file, which can't hold " + lost.map((s) => words(card, s)).join(', ') + '. Untick it or choose another profile.')
      }
      if (e.rules) {
        const all = rows(card, 'fx-audio').concat(rows(card, 'fx-subs')).map((tr) => tr.dataset.sel)
        const would = []
        const drop = ticked.filter((s) => !e.keeps.includes(s))
        const add = all.filter((s) => !ticked.includes(s) && e.keeps.includes(s))
        if (drop.length) would.push('leave out ' + drop.map((s) => words(card, s)).join(', '))
        if (add.length) would.push('keep ' + add.map((s) => words(card, s)).join(', '))
        if (e.adds) would.push('make a new ' + e.adds.join(' and a new ') + ' track')
        if (would.length) lines.push('Profile ' + e.name + ' has its own track choices, and they differ from your ticks. Your ticks are used. The profile alone would ' + would.join('; ') + '.')
      }
      if (e.picture) lines.push('Profile ' + e.name + ' leaves this picture as it is (' + e.picture + ').')
    }
    box.replaceChildren(...lines.map((text) => Object.assign(document.createElement('p'), { textContent: text })))
    box.hidden = !lines.length
    box.classList.toggle('bad', stop)
    return stop
  }
  return {
    all, rows, kept, warn,
    // The kept tracks in order, as the plugin reads them.
    spec: (card) => rows(card, 'fx-audio').concat(rows(card, 'fx-subs')).filter(kept).map(item).join('.'),
    start(card) {
      // With the other buttons, under the tracks.
      const how = card.querySelector('.fx-how')
      if (how && card.querySelector('tr[data-tidy]')) {
        const b = document.createElement('button')
        b.type = 'button'
        b.className = 'fx-tidy'
        how.append(b)
        label(card)
      }
      const audio = card.querySelector('tbody.fx-audio')
      if (audio && card.querySelector('tr[data-has=""]')) {
        const note = document.createElement('p')
        note.className = 'note'
        note.textContent = 'A track names no language. Pick one for it, or it stays unlabelled.'
        ;(audio.closest('.fx-scroll') || audio.closest('table')).before(note)
      }
      const nodef = card.querySelector('.fx-nodef')
      if (nodef && !rows(card, 'fx-subs').some((tr) => tr.querySelector('.fx-def').checked)) nodef.checked = true
    },
    // Moving and unticking rows.
    click(t) {
      const tr = t.closest('tr'), c = t.classList
      if (c.contains('fx-tidy')) {
        const card = t.closest('article'), done = tidied(card)
        // Undo puts back what each box held before; other edits stay.
        if (done.length) for (const row of done) nameBox(row).value = nameBox(row).dataset.before ?? row.dataset.old
        else for (const row of offered(card)) { nameBox(row).dataset.before = nameBox(row).value; nameBox(row).value = row.dataset.tidy }
        label(card)
        return true
      }
      if (c.contains('fx-up') && tr.previousElementSibling) tr.parentNode.insertBefore(tr, tr.previousElementSibling)
      else if (c.contains('fx-down') && tr.nextElementSibling) tr.parentNode.insertBefore(tr.nextElementSibling, tr)
      else if (c.contains('fx-keep')) tr.className = t.checked ? '' : 'off'
      else return false
      return true
    },
    load(src, lost) {
      const s = document.createElement('script')
      s.src = src + '?n=' + Date.now()
      s.onload = () => s.remove()
      s.onerror = () => { s.remove(); lost && lost() }
      document.head.append(s)
    },
  }
})()
</script>{{end}}

{{define "fxcss"}}<style>
.fx{display:grid;grid-template-columns:92px minmax(0,1fr);gap:16px}
.fx-art{width:100%;aspect-ratio:2/3;border-radius:8px;object-fit:cover;background:var(--surface-3)}
.fx table input[type=text]{min-height:34px;min-width:160px}
.fx table select{min-height:34px;width:auto}
.fx tr[data-has=""] .fx-lang:has(option[value=""]:checked){border-color:var(--accent)}
.fx table input[type=checkbox]{width:18px;height:18px;appearance:auto;border-radius:4px;accent-color:var(--fill);background:none}
.fx table input[type=checkbox]::after{content:none}
.fx-scroll{overflow-x:auto}
.fx-move{white-space:nowrap}
.fx-move button{min-height:28px;padding:0 8px;margin-right:2px}
.fx-mark{display:flex;gap:6px;align-items:center;font-weight:400}
.fx tr.off td:nth-child(n+3){opacity:.45}
.fx-warn{border:1px solid var(--accent);border-radius:8px;padding:8px 10px;margin:12px 0 8px;font-size:13px;overflow-wrap:anywhere}
.fx-warn p{margin:0}
.fx-warn p+p{margin-top:6px}
.fx-how{display:flex;flex-wrap:wrap;gap:8px 12px;align-items:flex-end;margin-top:12px}
.fx-how label{margin:0;min-width:0;max-width:100%}
.fx-how select{width:auto;max-width:100%}
.fx-how select,.fx-how button{height:40px;min-height:40px;margin-bottom:0}
.fx-sides{display:grid;grid-template-columns:repeat(auto-fit,minmax(220px,1fr));gap:8px;margin:8px 0}
.fx-side{border:1px solid var(--line);border-radius:8px;padding:8px 10px;font-size:13px;min-width:0;overflow-wrap:anywhere}
.fx-side span,.fx-side b{display:block}
.fx h3{margin:12px 0 4px;font-size:15px}
.fx-pick label{display:flex;gap:10px;align-items:center;font-weight:400;padding:6px 0;margin:0;overflow-wrap:anywhere}
.fx-pick label b{font-weight:600}
.fx-pick input{width:18px;height:18px;appearance:auto;accent-color:var(--fill);background:none;flex:none}
.fx-pick input::after{content:none}
.fx-head{display:flex;gap:16px;align-items:center;margin-bottom:12px}
.fx-head img{width:56px;border-radius:6px}
.fx-one{display:block}
@media(max-width:600px){.fx{grid-template-columns:56px minmax(0,1fr);gap:12px}.fx.fx-one{display:block}}
</style>{{end}}`

// titleTmpl is the page behind "More" on a title.
const titleTmpl = `{{define "fxcard"}}{{$langs := .Languages}}{{$profiles := .Profiles}}{{with .F}}{{$f := .}}
<article class="card fx fx-one" data-key="{{.ID}}" data-effects="{{.Effects}}"{{if .Chapters}} data-chapters="{{.Chapters}}"{{end}}>
<div class="card-head"><strong>{{.Name}}</strong><span class="chip fx-chip" hidden></span></div>
<p class="note">{{if .Facts}}{{.Facts}} · {{end}}{{.Size}}</p>
{{if .Chapters}}<p class="note">Saving also puts {{.Chapters}} chapter name(s) in English.</p>{{end}}
{{if .Why}}<p>{{.Why}}</p>{{end}}
<div class="progress fx-prog" hidden><progress max="100"></progress><span class="note fx-step"></span><a class="btn fx-cancel">Cancel</a></div>
{{if .Ready}}<div class="fx-edit">
<h3>Audio</h3><div class="fx-scroll"><table><tbody class="fx-audio">{{range .Audio}}{{template "fxrow" (fxrow . $langs (printf "a%d" $f.ID) $f.Names)}}{{end}}</tbody></table></div>
{{if .Subs}}<h3>Subtitles</h3><label class="fx-mark"><input type="radio" class="fx-nodef" name="s{{.ID}}"> no default subtitle</label>
<div class="fx-scroll"><table><tbody class="fx-subs">{{range .Subs}}{{template "fxrow" (fxrow . $langs (printf "s%d" $f.ID) $f.Names)}}{{end}}</tbody></table></div>{{end}}
<h3>Transcode</h3>
<div class="fx-how"><label>Video<select class="fx-profile"><option value="0">No transcode (copy as it is)</option>{{range $profiles}}<option value="{{.ID}}">Profile: {{.Name}}</option>{{end}}</select></label>
<button type="button" class="primary fx-go" disabled>Apply</button></div>
<div class="fx-warn" role="status" hidden></div>
<p class="note">A profile sets the picture and the kind of file. The audio and subtitles are the ones ticked here, in this order, copied as they are.</p>
</div>{{end}}
<p class="fx-state" hidden></p>
<p class="fx-undo" hidden><a class="btn">Put the original back</a></p>
</article>{{end}}{{end}}

{{define "fxcards"}}<script>
// The editors of a title's files: what may be pressed, and where its job stands.
function fxCards(title) {
  const cards = []
  const api = { wire, follow, show: (jobs) => show(jobs) }
  const say = (card, text, bad) => { const p = card.querySelector('.fx-state'); p.textContent = text; p.className = 'fx-state' + (bad ? ' error' : ''); p.hidden = !text }
  const chip = (card, tone, text) => { const c = card.querySelector('.fx-chip'); c.className = 'chip fx-chip ' + tone; c.textContent = text; c.hidden = !text }
  // Nothing to do until a track or the picture is changed.
  function check(card) {
    const go = card.querySelector('.fx-go')
    if (!go) return
    const audio = FX.rows(card, 'fx-audio').filter(FX.kept).length
    go.disabled = FX.warn(card) || !audio || (card.querySelector('.fx-profile').value === '0' && FX.spec(card) === card.dataset.was)
  }
  let waiting = false
  function follow() {
    if (waiting || window.expired) return
    waiting = true
    setTimeout(() => { waiting = false; if (document.hidden) return follow(); FX.load('edits-' + title + '.js', follow) }, 2000)
  }
  function show(jobs) {
    for (const card of cards) {
      const j = jobs.find((x) => x.key === card.dataset.key)
      if (!j) continue
      const prog = card.querySelector('.fx-prog'), edit = card.querySelector('.fx-edit'), undo = card.querySelector('.fx-undo')
      prog.hidden = !j.active
      // Its tracks are not those of the file any more once it is saved.
      if (edit) edit.hidden = j.active || (card.dataset.ran === '1' && j.state === 'done')
      undo.hidden = !j.undo
      if (j.undo) undo.querySelector('a').href = 'restore-' + j.id + '.html'
      if (j.active) {
        card.dataset.ran = '1'
        const bar = prog.querySelector('progress')
        if (j.state === 'running' && j.percent > 0) bar.value = j.percent; else bar.removeAttribute('value')
        prog.querySelector('.fx-step').textContent = j.state === 'queued' ? 'waiting to start' : j.text + (j.percent > 0 && j.percent < 100 ? ' ' + j.percent + '%' : '')
        prog.querySelector('.fx-cancel').href = 'canceledit-' + j.id + '-' + title + '.html'
        chip(card, 'red', j.state === 'queued' ? 'Waiting' : 'Working')
        say(card, '')
        follow()
      } else if (j.state === 'done') {
        chip(card, 'ok', 'Saved')
        say(card, j.text)
      } else {
        chip(card, j.state === 'failed' ? 'fail' : '', j.state === 'failed' ? 'Failed' : '')
        if (j.state === 'failed') say(card, j.text, true)
        check(card)
      }
    }
  }
  window.edits = (answer) => {
    if (Array.isArray(answer)) { show(answer); if (api.listen) api.listen(answer); return }
    const card = cards.find((c) => c.dataset.key === answer.key)
    if (!card) return
    if (answer.error) { card.querySelector('.fx-go').disabled = false; say(card, answer.error, true); return }
    FX.load('edits-' + title + '.js', follow)
  }
  function apply(card) {
    const go = card.querySelector('.fx-go'), spec = FX.spec(card)
    if (spec.length > 3000) return say(card, 'Those track names are too long to send; shorten them.', true)
    go.disabled = true
    card.dataset.ran = '1'
    say(card, '')
    FX.load('tx/' + title + '/' + card.dataset.key + '/' + card.querySelector('.fx-profile').value + '/' + spec + '.js',
      () => { go.disabled = false; say(card, "HolyArrs didn't answer. Reload the page and try again.", true) })
  }
  function wire(card) {
    cards.push(card)
    if (!card.querySelector('.fx-go')) return
    FX.start(card)
    // Names already tidied, or chapters to tidy, are a change waiting.
    const boxes = FX.all(card, 'tr[data-old] .fx-name'), shown = boxes.map((b) => b.value)
    boxes.forEach((b) => { b.value = b.closest('tr').dataset.old })
    card.dataset.was = card.dataset.chapters ? '' : FX.spec(card) // the file as it is
    boxes.forEach((b, i) => { b.value = shown[i] })
    check(card)
    card.addEventListener('change', () => check(card))
    card.addEventListener('click', (e) => {
      if (FX.click(e.target)) check(card)
      else if (e.target.classList.contains('fx-go')) apply(card)
    })
  }
  return api
}
</script>{{end}}

{{define "edit"}}{{template "fxcss"}}
{{$t := .Title}}{{$langs := .Languages}}{{$profiles := .Profiles}}
<div class="fx-head">{{if .Poster}}<img src="{{.Poster}}" alt="">{{end}}<h2>{{.Name}}</h2></div>
<p class="error" id="fx-note" role="alert" hidden></p>
{{if .Blocked}}<div class="card"><p><strong>{{if eq .Blocked 1}}A download for this title is{{else}}{{.Blocked}} downloads for this title are{{end}} blocked over audio language.</strong></p>
<p><a class="btn primary" href="blocked-{{$t}}.html">Fix it in Blocked imports</a></p></div>{{end}}
{{if .Trash}}<details class="card"><summary><strong>Trash ({{len .Trash}})</strong> replaced originals of this title</summary>
{{range .Trash}}<p>{{.Title}} <span class="note">{{.Text}}</span> {{range .Links}}<a class="btn" href="{{.Href}}">{{.Text}}</a>{{end}}</p>{{end}}</details>{{end}}
{{if .Seasons}}{{template "show" .}}
{{else if .Pick}}
<p class="note">Tick the files to change, then press Choose tracks.</p>
{{range .Pick}}<div class="card fx-pick">{{if .Name}}<label><input type="checkbox" class="fx-season"> <b>{{.Name}}</b></label>{{end}}
{{range .Files}}<label><input type="checkbox" class="fx-file" value="{{.ID}}"{{if .Why}} disabled{{end}}> <span>{{.Name}} <span class="note">{{.Size}}{{if .Why}} · {{.Why}}{{end}}</span></span></label>{{end}}</div>{{end}}
<div class="fx-how"><button type="button" class="primary" id="fx-choose" disabled>Choose tracks</button></div>
{{else if .Files}}
<p class="note">Saving rewrites the file in your Library. The original is {{.Originals}}</p>
{{if .Others}}<div class="actions"><a class="btn" href="title-{{$t}}.html">Choose other files</a></div>{{end}}
{{if gt (len .Files) 1}}<div class="card"><div class="fx-how"><label>Transcode all of these<select id="fx-allprofile"><option value="0">No transcode (copy as it is)</option>{{range $profiles}}<option value="{{.ID}}">Profile: {{.Name}}</option>{{end}}</select></label>
<button type="button" class="primary" id="fx-all">Apply to all {{len .Files}}</button></div>
<p class="note">Each file keeps the tracks ticked in its own box below.</p></div>{{end}}
{{range .Files}}{{template "fxcard" (fxcard . $langs $profiles)}}{{end}}
{{else}}<div class="card empty">This title has no files in your Library.</div>{{end}}
{{template "fxjs"}}{{template "fxcards"}}
{{if not .Seasons}}<script>
(function () {
  const title = {{$t}}
  const picks = FX.all(document, '.fx-file')
  const choose = document.getElementById('fx-choose')
  if (choose) {
    const chosen = () => picks.filter((p) => p.checked)
    document.addEventListener('change', (e) => {
      if (e.target.classList.contains('fx-season')) for (const p of FX.all(e.target.closest('.card'), '.fx-file:not(:disabled)')) p.checked = e.target.checked
      const n = chosen().length
      choose.disabled = !n || n > 30
      choose.textContent = n > 30 ? 'Pick 30 at most' : 'Choose tracks' + (n ? ' (' + n + ')' : '')
    })
    choose.addEventListener('click', () => { location.href = 'tracks-' + title + '-' + chosen().map((p) => p.value).join('.') + '.html' })
    return
  }
  const editors = fxCards(title)
  const cards = FX.all(document, 'article.fx')
  cards.forEach(editors.wire)
  const all = document.getElementById('fx-all')
  if (all) all.addEventListener('click', () => {
    const profile = document.getElementById('fx-allprofile').value
    let n = 0
    // One after another: each asks HolyArrs for one page.
    for (const card of cards) {
      const select = card.querySelector('.fx-profile')
      if (!select || card.querySelector('.fx-edit').hidden) continue
      select.value = profile
      check(card)
      const go = card.querySelector('.fx-go')
      if (!go.disabled) setTimeout(() => go.click(), 400 * n++)
    }
    const note = document.getElementById('fx-note')
    note.textContent = n ? '' : 'Nothing to change: pick a profile, or change some tracks.'
    note.hidden = !!n
  })
  editors.show({{.Jobs}})
})()
</script>{{end}}{{end}}

{{define "titlehome"}}<p><a href="index.html">Go to the dashboard</a></p>
<script>
(function () {
  const id = new URLSearchParams(location.search).get('title_id')
  location.replace((id && /^[0-9]+$/.test(id) ? 'title-' + id : 'index') + '.html' + location.search)
})()
</script>{{end}}`
