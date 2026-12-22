package main

// Finding a file or folder to run by typing part of its name.

import (
	"cmp"
	"encoding/base64"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	findShown = 50
	indexAge  = time.Minute // older than this and it is read again, behind the search
	indexWait = 3 * time.Second
)

// found is one folder or video file under a granted folder.
type found struct {
	path, root string
	name, text string // its own name, and its whole path inside the root, plain
	dir        bool
	depth      int
}

// index is the names under the granted folders, so that typing does not walk
// the disks again for every letter.
type index struct {
	mu       sync.Mutex
	list     []found
	at       time.Time     // when list was last finished; zero is never
	building chan struct{} // closed when the walk under way ends
}

// plainName is how names and queries are compared: lower case, with the marks
// releases use between words as spaces.
func plainName(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return r == ' ' || r == '.' || r == '_' || r == '-' || r == '/' || r == '\\' || r == '(' || r == ')' || r == '[' || r == ']'
	}), " ")
}

// entries gives what is indexed, and whether the first reading is still going.
func (x *index) entries(roots []root) ([]found, bool) {
	x.mu.Lock()
	if x.building == nil && time.Since(x.at) > indexAge {
		done := make(chan struct{})
		x.building = done
		go x.build(roots, done)
	}
	done, never := x.building, x.at.IsZero()
	x.mu.Unlock()
	// Only the first search waits; later ones use what is there.
	if never && done != nil {
		select {
		case <-done:
		case <-time.After(indexWait):
		}
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.list, x.at.IsZero()
}

func (x *index) build(roots []root, done chan struct{}) {
	var list []found
	seen := map[string]bool{}
	publish := func() {
		x.mu.Lock()
		defer x.mu.Unlock()
		// The first reading shows what it has so far; a later one replaces
		// the list only when it is whole.
		if x.at.IsZero() {
			x.list = slices.Clone(list)
		}
	}
	last := time.Now()
	for _, r := range roots {
		_ = filepath.WalkDir(r.Path, func(p string, e fs.DirEntry, err error) error {
			if err != nil || p == r.Path {
				return nil
			}
			if strings.HasPrefix(e.Name(), ".") { // the trash among them
				if e.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if !e.IsDir() && !(e.Type().IsRegular() && isVideo(p)) || seen[p] {
				return nil
			}
			seen[p] = true
			rel, err := filepath.Rel(r.Path, p)
			if err != nil {
				return nil
			}
			list = append(list, found{path: p, root: r.Path, name: plainName(e.Name()), text: plainName(rel),
				dir: e.IsDir(), depth: strings.Count(rel, string(filepath.Separator))})
			if time.Since(last) > 500*time.Millisecond {
				publish()
				last = time.Now()
			}
			return nil
		})
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	x.list, x.at, x.building = list, time.Now(), nil
	close(done)
}

// The kinds a search can be narrowed to; "" is both.
const (
	onlyFolders = "d"
	onlyFiles   = "f"
)

// search finds the entries of a kind with every word of the query in their path, and at
// least one in their own name: a show's name finds its folder, not each file
// in it, and "show s01e02" finds the episode.
func search(list []found, query, kind string) (out []found, total int) {
	words := strings.Fields(plainName(query))
	if len(words) == 0 {
		return nil, 0
	}
	for _, f := range list {
		// Narrowed before the cut to findShown, so that many matches of the
		// other kind can't crowd these out.
		if kind == onlyFolders && !f.dir || kind == onlyFiles && f.dir {
			continue
		}
		in := func(w string) bool { return strings.Contains(f.text, w) }
		own := slices.ContainsFunc(words, func(w string) bool { return strings.Contains(f.name, w) })
		if own && !slices.ContainsFunc(words, func(w string) bool { return !in(w) }) {
			out = append(out, f)
		}
	}
	slices.SortFunc(out, func(a, b found) int {
		if a.dir != b.dir {
			if a.dir {
				return -1
			}
			return 1
		}
		return cmp.Or(a.depth-b.depth, strings.Compare(a.text, b.text))
	})
	total = len(out)
	return out[:min(total, findShown)], total
}

type hit struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Where string `json:"where"`
	Dir   bool   `json:"dir"`
	Size  string `json:"size,omitempty"`
}

// findRequest answers the search box: the query, as URL base64, after "d." or
// "f." when only folders or only files are wanted.
func (s *site) findRequest(request string) (int, []byte) {
	kind, query, narrowed := strings.Cut(request, ".")
	if !narrowed {
		kind, query = "", request
	}
	raw, err := base64.RawURLEncoding.DecodeString(query)
	if err != nil || len(raw) > 200 || narrowed && kind != onlyFolders && kind != onlyFiles {
		return script("found", map[string]any{"q": request, "hits": []hit{}})
	}
	list, reading := s.index.entries(s.roots)
	matches, total := search(list, string(raw), kind)
	hits := []hit{}
	for _, f := range matches {
		where, err := filepath.Rel(f.root, filepath.Dir(f.path))
		if err != nil || where == "." {
			where = ""
		}
		h := hit{ID: s.id(f.path), Name: filepath.Base(f.path), Where: filepath.Join(f.root, where), Dir: f.dir}
		if !f.dir {
			h.Size = sizeOf(f.path)
		}
		hits = append(hits, h)
	}
	return script("found", map[string]any{"q": request, "hits": hits, "total": total, "reading": reading})
}
