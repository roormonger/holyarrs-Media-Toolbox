package main

// findTmpl is the search box on "Run a file now".
const findTmpl = `{{define "find"}}<div class="card">
<label>Search by name<input type="text" id="find" placeholder="A film, show or file name, such as: breaking s01e02" autocomplete="off"></label>
<div class="seg" id="find-kind" role="group" aria-label="Show"><button type="button" data-k="" class="on" aria-pressed="true">Both</button><button type="button" data-k="d" aria-pressed="false">Folders</button><button type="button" data-k="f" aria-pressed="false">Files</button></div>
<p class="note" id="found-note" role="status" hidden></p>
<div class="list" id="found"></div>
</div>
<p class="note">Or browse the folders:</p>
<script>
(function () {
  const box = document.getElementById('find'), note = document.getElementById('found-note'), out = document.getElementById('found')
  let timer, wanted = '', kind = ''
  const seg = document.getElementById('find-kind')
  const code = (text) => btoa(String.fromCharCode(...new TextEncoder().encode(text))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
  const say = (text) => { note.textContent = text; note.hidden = !text }
  function el(tag, text, cls) { const e = document.createElement(tag); e.textContent = text; if (cls) e.className = cls; return e }
  function ask() {
    const s = document.createElement('script')
    s.src = 'find/' + wanted + '.js?n=' + Date.now()
    s.onload = () => s.remove()
    s.onerror = () => { s.remove(); say("HolyArrs didn't answer. Type again to retry.") }
    document.head.append(s)
  }
  window.found = (answer) => {
    if (answer.q !== wanted) return
    out.textContent = ''
    for (const h of answer.hits) {
      const a = el('a', '')
      a.href = 'pick-' + h.id + '.html' + saved()
      a.append(el('span', h.name + (h.dir ? '/' : '')), el('span', (h.dir ? 'folder · ' : '') + (h.size ? h.size + ' · ' : '') + h.where, 'note'))
      out.append(a)
    }
    say(answer.reading ? 'Still reading your folders…' : !answer.hits.length ? 'Nothing found.' :
      answer.total > answer.hits.length ? 'Showing ' + answer.hits.length + ' of ' + answer.total + '. Type more to narrow it.' : '')
    if (answer.reading) { clearTimeout(timer); timer = setTimeout(ask, 1000) }
  }
  // The search and its kind, carried in the address so they are there on the way back.
  const saved = () => box.value.trim() || kind ? '#q=' + encodeURIComponent(box.value.trim()) + (kind ? '&k=' + kind : '') : ''
  function choose(k) {
    kind = k
    for (const b of seg.children) { b.classList.toggle('on', b.dataset.k === k); b.setAttribute('aria-pressed', b.dataset.k === k) }
  }
  seg.addEventListener('click', (e) => {
    if (!e.target.dataset || e.target.dataset.k === undefined) return
    choose(e.target.dataset.k)
    out.textContent = ''
    typed()
  })
  function typed() {
    clearTimeout(timer)
    const text = box.value.trim()
    try { history.replaceState(null, '', location.pathname + location.search + saved()) } catch (e) {}
    if (text.length < 2 || text.length > 60) { wanted = ''; out.textContent = ''; say(''); return }
    wanted = (kind ? kind + '.' : '') + code(text)
    say('Searching…')
    timer = setTimeout(ask, 250)
  }
  box.addEventListener('input', typed)
  // Coming back from a result shows the same search.
  if (location.hash.startsWith('#q=')) {
    const [q, k] = location.hash.slice(3).split('&k=')
    if (k === 'd' || k === 'f') choose(k)
    try { box.value = decodeURIComponent(q) } catch (e) {}
    typed()
  }
})()
</script>{{end}}`
