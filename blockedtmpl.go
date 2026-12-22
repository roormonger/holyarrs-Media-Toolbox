package main

// blockedTmpl is the Fix blocked imports page.
const blockedTmpl = `{{define "fxrow"}}<tr data-sel="{{.R.Sel}}" data-has="{{.R.Has}}" data-old="{{.R.Name}}"{{if .R.Tidy}} data-tidy="{{.R.Tidy}}" data-tidylang="{{.R.TidyLang}}"{{end}}>
<td><input type="checkbox" class="fx-keep" title="Keep" aria-label="Keep this track" checked></td>
<td class="fx-move"><button type="button" class="fx-up" title="Move up" aria-label="Move up">&#9650;</button><button type="button" class="fx-down" title="Move down" aria-label="Move down">&#9660;</button></td>
<td><select class="fx-lang" aria-label="Language"><option value="">{{.R.Now}}</option>{{$g := .R.Guess}}{{range .Languages}}<option value="{{.Code}}"{{if eq .Code $g}} selected{{end}}>{{.Name}}</option>{{end}}</select></td>
<td>{{.R.Info}}</td>
<td><input type="text" class="fx-name" aria-label="Track name" placeholder="No name" maxlength="120" value="{{if .R.Prefill}}{{.R.Tidy}}{{else}}{{.R.Name}}{{end}}"{{if not .Names}} disabled title="Track names can't be changed in this kind of file"{{end}}></td>
<td><label class="fx-mark"><input type="radio" class="fx-def" name="{{.Group}}"{{if .R.Def}} checked{{end}}> default</label></td>
{{if .R.Sub}}<td><label class="fx-mark"><input type="checkbox" class="fx-forced"{{if .R.Forced}} checked{{end}}> forced</label></td>{{end}}
</tr>{{end}}

{{define "blocked"}}{{template "fxcss"}}
<p class="note">Downloads HolyArrs didn't import because of their audio. Fixing one never changes the download itself.</p>
<p class="error" id="fx-note" role="alert" hidden></p>
{{if .Only}}<p><a href="blocked.html">Show all blocked imports</a></p>{{end}}
{{$langs := .Languages}}{{$profiles := .Profiles}}
{{range .Cards}}{{$c := .}}
<article class="card fx" data-key="{{.Key}}" data-req="{{.Slot}}/{{.Download}}/{{.Old}}" data-need="{{.Need}}" data-any="{{.Any}}" data-unlikely="{{.Unlikely}}" data-effects="{{.Effects}}">
<div>{{if .Poster}}<img class="fx-art" src="{{.Poster}}" alt="">{{else}}<div class="fx-art"></div>{{end}}</div>
<div style="min-width:0">
<div class="card-head"><strong>{{.Name}}</strong><span class="chip fx-chip {{if .Good}}ok{{else if and .Ready (not .Unlikely)}}wait{{else}}fail{{end}}">{{if .Good}}Ready to fix{{else if and .Ready (not .Unlikely)}}Pick a language{{else}}Can't fix yet{{end}}</span></div>
<p class="note">{{if .Reason}}HolyArrs: {{.Said}}{{else}}HolyArrs refused it without telling plugins why.{{end}}</p>
<p class="fx-why">{{.Why}}</p>
{{if and .Ready .Current}}<div class="fx-sides"><div class="fx-side"><span class="note">In your Library</span><b>{{.Current.Name}}</b><span>{{.Current.Size}} · {{.Current.Audio}}</span></div><div class="fx-side"><span class="note">This download</span><b>{{.Incoming.Name}}</b><span>{{.Incoming.Size}} · {{.Incoming.Audio}}</span></div></div>{{end}}
<div class="progress fx-prog" hidden><progress max="100"></progress><span class="note fx-step"></span><a class="btn fx-cancel">Cancel</a></div>
{{if .Ready}}<div class="fx-edit">
<h3>Audio</h3><div class="fx-scroll"><table><tbody class="fx-audio">{{range .Audio}}{{template "fxrow" (fxrow . $langs (print "a" $c.Key) $c.NamesStick)}}{{end}}</tbody></table></div>
{{if .Subs}}<h3>Subtitles</h3><label class="fx-mark"><input type="radio" class="fx-nodef" name="s{{.Key}}"> no default subtitle</label>
<div class="fx-scroll"><table><tbody class="fx-subs">{{range .Subs}}{{template "fxrow" (fxrow . $langs (print "s" $c.Key) $c.NamesStick)}}{{end}}</tbody></table></div>{{end}}
<h3>Transcode</h3>
<div class="fx-how"><label>Video<select class="fx-profile"><option value="0">No transcode (copy as it is)</option>{{range $profiles}}<option value="{{.ID}}">Profile: {{.Name}}</option>{{end}}</select></label>
<button type="button" class="primary fx-go"{{if not .Good}} disabled{{end}}>{{if .Current}}Fix and replace{{else}}Fix{{end}}</button></div>
{{if .Current}}<p class="note">Your current file goes to HolyArrs' Recently deleted.</p>{{end}}
<div class="fx-warn" role="status" hidden></div>
<p class="note">A profile sets the picture and the kind of file. The audio and subtitles are the ones ticked here, in this order, copied as they are.</p>
</div>{{end}}
<p class="fx-state" hidden></p>
</div></article>{{end}}
{{if not .Cards}}<div class="card empty">Nothing here that a track change can fix.</div>{{end}}
{{if .Recent}}<h2>Recent fixes</h2><div class="card list">{{range .Recent}}<p><strong>{{.Name}}</strong> <span class="note">{{if .Failed}}Failed: {{end}}{{.Text}} · {{.When}}</span></p>{{end}}</div>{{end}}
{{template "fxjs"}}
<script>
(function () {
  const { all, rows, kept } = FX
  const cards = all(document, 'article.fx')
  // The same question the plugin asks before it starts.
  function check(card) {
    const go = card.querySelector('.fx-go')
    if (!go) return
    const langs = rows(card, 'fx-audio').filter(kept).map((tr) => tr.querySelector('.fx-lang').value || tr.dataset.has)
    const need = card.dataset.need ? card.dataset.need.split(',') : []
    const hit = (n) => langs.includes(n)
    const good = langs.length > 0 && (!need.length || (card.dataset.any === 'true' ? need.some(hit) : need.every(hit)))
    go.disabled = FX.warn(card) || !good
    chip(card, good ? 'ok' : card.dataset.unlikely === 'true' ? 'fail' : 'wait', good ? 'Ready to fix' : card.dataset.unlikely === 'true' ? "Can't fix yet" : 'Pick a language')
  }
  function chip(card, tone, text) { const c = card.querySelector('.fx-chip'); c.className = 'chip fx-chip ' + tone; c.textContent = text }
  function say(card, text, bad) { const p = card.querySelector('.fx-state'); p.textContent = text; p.className = 'fx-state' + (bad ? ' error' : ''); p.hidden = !text }

  let waiting = false, timer
  function follow() {
    if (waiting) return
    waiting = true
    timer = setTimeout(() => { waiting = false; if (document.hidden) return follow(); FX.load('blocked.js', follow) }, 2000)
  }
  // The tab's number, as cards get fixed.
  function tally() {
    const n = {{.Total}} - cards.filter((c) => c.dataset.done).length
    document.querySelector('nav.seg a[href="blocked.html"]').textContent = 'Blocked imports' + (n ? ' (' + n + ')' : '')
  }
  function show(jobs) {
    for (const card of cards) {
      const j = jobs.find((x) => x.key === card.dataset.key)
      if (!j) continue
      const prog = card.querySelector('.fx-prog'), edit = card.querySelector('.fx-edit')
      prog.hidden = !j.active
      if (edit) edit.hidden = j.active || j.state === 'done'
      if (j.active) {
        card.dataset.ran = '1'
        const bar = prog.querySelector('progress')
        if (j.state === 'running' && j.percent > 0) bar.value = j.percent; else bar.removeAttribute('value')
        prog.querySelector('.fx-step').textContent = j.state === 'queued' ? 'waiting to start' : j.text + (j.percent > 0 && j.percent < 100 ? ' ' + j.percent + '%' : '')
        prog.querySelector('.fx-cancel').href = 'cancelfix-' + j.id + '.html'
        chip(card, 'red', 'Fixing')
        say(card, '')
        follow()
      } else if (j.state === 'done') {
        chip(card, 'ok', 'Fixed')
        say(card, j.text)
        card.dataset.done = '1'
        tally()
      } else if (j.state !== 'cancelled') {
        check(card)
        say(card, 'Fix failed: ' + j.text, true)
      } else {
        check(card)
      }
    }
  }
  window.fixes = (answer) => {
    if (Array.isArray(answer)) return show(answer)
    const card = cards.find((c) => c.dataset.key === answer.key)
    if (!card) return
    if (answer.error) { card.querySelector('.fx-go').disabled = false; say(card, answer.error, true); return }
    FX.load('blocked.js', follow)
  }
  for (const card of cards) {
    FX.start(card)
    card.addEventListener('change', () => check(card))
    card.addEventListener('click', (e) => {
      const t = e.target
      if (FX.click(t)) check(card)
      else if (t.classList.contains('fx-go')) {
        const spec = FX.spec(card)
        if (spec.length > 3000) return say(card, 'Those track names are too long to send; shorten them.', true)
        t.disabled = true
        say(card, '')
        FX.load('fix/' + card.dataset.req + '/' + card.querySelector('.fx-profile').value + '/' + spec + '.js',
          () => { t.disabled = false; say(card, "HolyArrs didn't answer. Reload the page and try again.", true) })
      }
    })
  }
  show({{.Jobs}})
})()
</script>{{end}}`
