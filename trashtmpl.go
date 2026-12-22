package main

// trashTmpl is the list on the Trash tab, with its search and sort.
const trashTmpl = `{{define "bin"}}<div class="card">
<label>Search the trash<input type="text" id="bin-find" placeholder="A show, film or file name" autocomplete="off"></label>
<div class="seg" id="bin-sort" role="group" aria-label="Sort"><button type="button" data-k="new">Newest</button><button type="button" data-k="old">Oldest</button><button type="button" data-k="big">Largest</button></div>
<p class="note" id="bin-none" role="status" hidden>Nothing found.</p>
</div>
<div id="bin">{{$busy := .Busy}}{{range .Groups}}
<div class="card bin-group" data-name="{{.Name}}" data-day="{{.Day}}" data-size="{{.Size}}">
<div class="card-head"><strong>{{.Name}}</strong></div>
{{if .Drop}}<p class="note">{{.Text}}</p>
{{if not $busy}}<div class="actions">{{if .Back}}<a class="btn" href="trashgroupback-{{.ID}}.html">Put all back</a>{{end}}<a class="btn destructive" href="trashgroupdrop-{{.ID}}.html">Delete all now</a></div>{{end}}
<details class="bin-files"><summary>Files</summary>{{end}}
{{range .Items}}<div class="bin-item" data-name="{{.Name}}" data-day="{{.Day}}" data-size="{{.Size}}">
<p class="bin-name">{{.Name}}</p><p class="note">{{.Text}}</p>
{{if not $busy}}<div class="actions"><a class="btn primary" href="untrash-{{.ID}}-0.html">Put it back</a><a class="btn destructive" href="trashdrop-{{.ID}}.html">Delete now</a></div>{{end}}
</div>{{end}}
{{if .Drop}}</details>{{end}}
</div>{{end}}</div>
<script>
(function () {
  const box = document.getElementById('bin-find'), seg = document.getElementById('bin-sort'), list = document.getElementById('bin'), none = document.getElementById('bin-none')
  // The search and sort stay while the person goes between pages.
  const kept = named().bin || {}
  let sort = kept.sort || 'new'
  box.value = kept.q || ''
  const by = (a, b) => sort === 'big' ? b.dataset.size - a.dataset.size : (sort === 'old' ? 1 : -1) * a.dataset.day.localeCompare(b.dataset.day)
  function arrange() {
    for (const b of seg.children) { b.classList.toggle('on', b.dataset.k === sort); b.setAttribute('aria-pressed', b.dataset.k === sort) }
    const sorted = (parent, cls) => [...parent.children].filter((e) => e.classList.contains(cls)).sort(by).forEach((e) => parent.append(e))
    sorted(list, 'bin-group')
    for (const g of list.children) sorted(g.querySelector('.bin-files') || g, 'bin-item')
    const words = box.value.toLowerCase().split(/\s+/).filter(Boolean)
    let shown = 0
    for (const g of list.children) {
      let any = false
      for (const i of g.querySelectorAll('.bin-item')) {
        const text = (g.dataset.name + ' ' + i.dataset.name).toLowerCase()
        i.hidden = !words.every((w) => text.includes(w))
        any = any || !i.hidden
      }
      g.hidden = !any
      if (any) shown++
      // Matches are opened; clearing the box shuts what the search opened.
      const d = g.querySelector('details')
      if (d && words.length && !d.open) { d.open = true; d.dataset.found = '1' }
      else if (d && !words.length && d.dataset.found) { d.open = false; delete d.dataset.found }
    }
    none.hidden = shown > 0
    const all = named()
    all.bin = { q: box.value, sort }
    window.name = JSON.stringify(all)
  }
  box.addEventListener('input', arrange)
  seg.addEventListener('click', (e) => { if (e.target.dataset && e.target.dataset.k) { sort = e.target.dataset.k; arrange() } })
  arrange()
})()
</script>{{end}}`
