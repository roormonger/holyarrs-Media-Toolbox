package main

// The Largest files tab: the files of each Library in one list by size, so the
// episodes of every show are together. The page asks for the titles a few at a
// time, as each costs a call to HolyArrs.

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"net/http"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sizesAtOnce = 6   // titles asked about at the same time
	sizesMost   = 200 // titles in one answer
	sizesBudget = 3 * time.Second
	// HolyArrs turns down a page answer of about 16 MB; this many files are
	// about 3 MB.
	sizesMostFiles = 20000
)

type sizeFile struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
	// The Library folder it is in, 0 when HolyArrs does not say.
	Library int64 `json:"library"`
}

// sizeLibrary is a Library folder the page can list.
type sizeLibrary struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Movie bool   `json:"movie"`
}

type sizeTitle struct {
	ID    int64      `json:"id"`
	Movie bool       `json:"movie"`
	Name  string     `json:"name"`
	Files []sizeFile `json:"files"`
}

type sizeAnswer struct {
	Libraries []sizeLibrary `json:"libraries"`

	Titles []sizeTitle `json:"titles"`
	Next   int         `json:"next"` // where to carry on; Total when done
	Total  int         `json:"total"`
	Failed int         `json:"failed"` // titles that could not be read
	Error  string      `json:"error"`
}

// sizesRequest answers the page with the titles from the from-th on.
func (s *site) sizesRequest(ctx context.Context, from string) (int, []byte) {
	n, err := strconv.Atoi(from)
	if err != nil || n < 0 {
		return http.StatusNotFound, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out := sizeAnswer{Libraries: []sizeLibrary{}, Titles: []sizeTitle{}}
	if s.q.hub == nil {
		out.Error = "HolyArrs can't be reached"
		return script("sizes", out)
	}
	// A title added a moment ago belongs in a list that has just been opened.
	if n == 0 {
		s.q.hub.forgetTitles()
	}
	titles, err := s.q.hub.allTitles(ctx)
	if err != nil {
		log.Printf("could not list the titles: %v", err)
		out.Error = "HolyArrs did not list its titles."
		return script("sizes", out)
	}
	folders, err := s.q.hub.folders(ctx)
	if err != nil {
		log.Printf("could not list the Library folders: %v", err)
		out.Error = "HolyArrs did not list its libraries."
		return script("sizes", out)
	}
	for _, f := range folders {
		if f.Kind == "show" || f.Kind == "movie" {
			name := cmp.Or(f.Label, path.Base(filepath.ToSlash(f.Path)))
			out.Libraries = append(out.Libraries, sizeLibrary{ID: f.ID, Name: name, Movie: f.Kind == "movie"})
		}
	}
	// Shows first, as the page opens on the first one.
	slices.SortFunc(out.Libraries, func(a, b sizeLibrary) int {
		if a.Movie != b.Movie {
			if a.Movie {
				return 1
			}
			return -1
		}
		return cmp.Compare(a.ID, b.ID)
	})
	var wanted []titleView
	for _, t := range titles {
		if t.Kind == "show" || t.Kind == "movie" {
			wanted = append(wanted, t)
		}
	}
	// An order that holds between one answer and the next, shows first as the
	// page opens on episodes.
	slices.SortFunc(wanted, func(a, b titleView) int {
		return cmp.Or(strings.Compare(b.Kind, a.Kind), cmp.Compare(a.ID, b.ID))
	})
	out.Total = len(wanted)
	start, at, listed := time.Now(), min(n, len(wanted)), 0
	for at < len(wanted) && at-n < sizesMost && listed < sizesMostFiles && (at == n || time.Since(start) < sizesBudget) {
		batch := wanted[at:min(at+sizesAtOnce, len(wanted))]
		read := make([]*sizeTitle, len(batch))
		var wg sync.WaitGroup
		for i, t := range batch {
			wg.Go(func() { read[i] = s.titleSizes(ctx, t) })
		}
		wg.Wait()
		done := 0
		for _, r := range read {
			// The rest of the batch is read again for the next answer.
			if listed >= sizesMostFiles {
				break
			}
			done++
			if r == nil {
				out.Failed++
			} else if len(r.Files) > 0 {
				out.Titles = append(out.Titles, *r)
				listed += len(r.Files)
			}
		}
		at += done
	}
	out.Next = at
	return script("sizes", out)
}

// titleSizes are a title's files that are on disk, nil when they can't be read.
func (s *site) titleSizes(ctx context.Context, t titleView) *sizeTitle {
	files, versions, err := s.q.hub.copies(ctx, t.ID)
	if err != nil {
		log.Printf("could not read the files of title %d: %v", t.ID, err)
		return nil
	}
	out := &sizeTitle{ID: t.ID, Movie: t.Kind == "movie", Name: t.Name}
	if t.Year > 0 {
		out.Name = fmt.Sprintf("%s (%d)", t.Name, t.Year)
	}
	for _, f := range files {
		if f.State == "" || f.State == "present" {
			one := sizeFile{ID: f.ID, Name: path.Base(f.RelativePath), Size: f.Size}
			// A file names its version, and the version its Library folder.
			for _, v := range versions {
				if v.ID == f.VersionID || len(versions) == 1 {
					one.Library = v.FolderID
				}
			}
			out.Files = append(out.Files, one)
		}
	}
	return out
}

// sizesTmpl is the list on the Largest files tab.
const sizesTmpl = `{{define "sizes"}}{{template "fxjs"}}
<style>
#sz-sort{margin:8px 0}
#sz-lib{display:inline-flex;flex-wrap:wrap;max-width:100%;margin-bottom:12px}
#sz-lib button{overflow-wrap:anywhere}
#sz-list .sz-row{display:flex;gap:12px;align-items:center;justify-content:space-between;min-height:52px;padding:10px 0;color:inherit;text-decoration:none}
#sz-list .sz-row+.sz-row{border-top:1px solid var(--line)}
#sz-list .sz-row:hover{color:var(--accent)}
#sz-list .sz-name{min-width:0;overflow-wrap:anywhere}
#sz-list .sz-name .note{display:block}
#sz-list .sz-size{flex:none;font-weight:600;white-space:nowrap}
</style>
<div class="card">
<div class="seg" id="sz-lib" role="group" aria-label="Library" hidden></div>
<label>Search<input type="text" id="sz-find" placeholder="A title or file name" autocomplete="off"></label>
<div class="seg" id="sz-sort" role="group" aria-label="Sort"><button type="button" data-k="big">Largest</button><button type="button" data-k="small">Smallest</button></div>
<p class="note" id="sz-says" role="status">Reading your library…</p>
</div>
<div class="card" id="sz-list" hidden></div>
<div class="actions"><button type="button" id="sz-more" hidden>Show more</button></div>
<script>
document.addEventListener('DOMContentLoaded', function () {
  const $ = (id) => document.getElementById(id)
  const box = $('sz-find'), libs = $('sz-lib'), seg = $('sz-sort'), list = $('sz-list'), more = $('sz-more'), says = $('sz-says')
  const step = 200
  // The search and sort stay while the person goes between pages.
  const kept = named().sizes || {}
  let sort = kept.sort || 'big', lib = kept.lib || '', libraries = [], shown = step, rows = [], failed = 0, done = false, problem = '', progress = ''
  box.value = kept.q || ''
  const size = (n) => n < 1073741824 ? Math.round(n / 1048576) + ' MB' : (n / 1073741824).toFixed(1) + ' GB'
  const el = (tag, cls, text) => { const e = document.createElement(tag); e.className = cls; if (text) e.textContent = text; return e }
  const mark = (group, on) => { for (const b of group.children) { b.classList.toggle('on', b.dataset.k === on); b.setAttribute('aria-pressed', b.dataset.k === on) } }
  // One button for each Library, by its own name.
  function buttons() {
    const all = libraries.slice()
    if (rows.some((r) => !all.some((l) => String(l.id) === r.lib))) all.push({ id: 0, name: 'Other', movie: false })
    if (done || all.some((l) => String(l.id) === lib)) { if (!all.some((l) => String(l.id) === lib)) lib = all.length ? String(all[0].id) : '' }
    // Rebuilt only when they differ, or each answer would take the focus away.
    const made = JSON.stringify(all)
    if (libs.dataset.made !== made) {
      libs.dataset.made = made
      libs.textContent = ''
      for (const l of all) { const b = el('button', '', l.name); b.type = 'button'; b.dataset.k = String(l.id); libs.append(b) }
    }
    libs.hidden = !all.length
    return all.find((l) => String(l.id) === lib) || all[0] || { id: 0, movie: false }
  }
  function draw() {
    const here = buttons(), id = String(here.id), movies = here.movie
    mark(libs, id)
    mark(seg, sort)
    const words = box.value.toLowerCase().split(/\s+/).filter(Boolean)
    const hits = rows.filter((r) => r.lib === id && words.every((w) => r.text.includes(w)))
    hits.sort((a, b) => (sort === 'big' ? b.size - a.size : a.size - b.size) || a.text.localeCompare(b.text))
    list.textContent = ''
    for (const r of hits.slice(0, shown)) {
      const a = el('a', 'sz-row'), name = el('span', 'sz-name', r.movie ? r.title : r.name)
      a.href = 'title-' + r.tid + '.html' + (r.movie ? '' : '#ep=' + r.id)
      name.append(el('span', 'note', r.movie ? r.name : r.title))
      a.append(name, el('span', 'sz-size', size(r.size)))
      list.append(a)
    }
    list.hidden = !hits.length
    more.hidden = hits.length <= shown
    const total = hits.reduce((n, r) => n + r.size, 0)
    const many = (n, one) => n + ' ' + one + (n === 1 ? '' : 's')
    const shows = new Set(hits.map((r) => r.tid)).size
    let text = many(hits.length, movies ? 'movie file' : 'episode') + (words.length ? ' found' : movies ? '' : ' in ' + many(shows, 'show')) + ', ' + size(total) + ' in all.'
    if (!done) text = progress || 'Reading your library…'
    else if (!rows.some((r) => r.lib === id)) text = failed ? 'Nothing to list.' : 'Nothing on disk in this library.'
    if (failed) text += ' ' + many(failed, 'title') + ' could not be read; reload to try again.'
    says.textContent = problem || text
    says.className = problem ? 'error' : 'note'
    const all = named()
    all.sizes = { q: box.value, sort, lib }
    window.name = JSON.stringify(all)
  }
  const lost = () => { done = true; problem = "HolyArrs didn't answer. Reload the page and try again."; draw() }
  window.sizes = (answer) => {
    if (answer.error) { done = true; problem = answer.error; return draw() }
    libraries = answer.libraries
    for (const t of answer.titles) {
      for (const f of t.files) rows.push({ lib: String(f.library), movie: t.movie, tid: t.id, title: t.name, id: f.id, name: f.name, size: f.size, text: (t.name + ' ' + f.name).toLowerCase() })
    }
    failed += answer.failed
    done = answer.next >= answer.total
    progress = 'Reading your library: ' + answer.next + ' of ' + answer.total + '…'
    draw()
    if (!done && !window.expired) FX.load('sizes/' + answer.next + '.js', lost)
  }
  box.addEventListener('input', () => { shown = step; draw() })
  seg.addEventListener('click', (e) => { if (e.target.dataset && e.target.dataset.k) { sort = e.target.dataset.k; shown = step; draw() } })
  libs.addEventListener('click', (e) => { if (e.target.dataset && e.target.dataset.k) { lib = e.target.dataset.k; shown = step; draw() } })
  more.addEventListener('click', () => { shown += step; draw() })
  draw()
  FX.load('sizes/0.js', lost)
})
</script>{{end}}`
