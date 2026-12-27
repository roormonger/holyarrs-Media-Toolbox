package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// hub asks HolyArrs about titles, downloads and Library folders, and keeps the
// posters the dashboard shows, as a plugin page cannot load them from HolyArrs.
type hub struct {
	c   *client
	art string // where posters are kept

	mu       sync.Mutex
	titles   []titleView
	titlesAt time.Time
	next     time.Time // when a job may ask HolyArrs again
}

// info is what HolyArrs knows about the title a job works on.
type info struct {
	TitleID  int64   `json:"title_id,omitempty"`
	Name     string  `json:"name,omitempty"`
	Year     int     `json:"year,omitempty"`
	Overview string  `json:"overview,omitempty"`
	Folders  []int64 `json:"folders,omitempty"` // Library folder ids
	Poster   string  `json:"poster,omitempty"`  // a file the page may load
	Episodes []struct {
		Season  int    `json:"season"`
		Episode int    `json:"episode"`
		Label   string `json:"label"`
		Name    string `json:"name"`
	} `json:"episodes,omitempty"`
}

type libraryFolder struct {
	ID    int64  `json:"id"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
	Path  string `json:"path"`
	// LookOnly folders are never changed.
	LookOnly bool `json:"look_only"`
}

type titleView struct {
	ID         int64    `json:"id"`
	Name       string   `json:"name"`
	Year       int      `json:"year"`
	Overview   string   `json:"overview"`
	FolderPath string   `json:"folder_path"`
	Folder     int64    `json:"library_folder_id"`
	Artwork    []string `json:"artwork"`
	Versions   []struct {
		Label      string `json:"label"`
		Folder     int64  `json:"library_folder_id"`
		FolderPath string `json:"folder_path"`
		LookOnly   bool   `json:"look_only"`
	} `json:"versions"`
}

const answerMax = 32 << 20

func (h *hub) get(ctx context.Context, path string, out any) error {
	// HolyArrs answers a plugin 600 times a minute, its pages included. A job can
	// wait: it asks 500 times a minute at most, so the pages keep working.
	job := ctx.Value(patient{}) != nil
	for again := time.Duration(0); ; again = 5 * time.Second {
		if job {
			h.mu.Lock()
			if now := time.Now(); h.next.Before(now) {
				h.next = now
			}
			wait := time.Until(h.next) + again
			h.next = h.next.Add(120 * time.Millisecond)
			h.mu.Unlock()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait):
			}
		}
		one, cancel := context.WithTimeout(ctx, 30*time.Second)
		status, raw, err := h.c.read(one, http.MethodGet, path, nil, answerMax)
		cancel()
		if err == nil {
			return json.Unmarshal(raw, out)
		}
		if !job || status != http.StatusTooManyRequests {
			return err
		}
	}
}

// patient marks the context of a job, which may wait for HolyArrs.
type patient struct{}

// folders are the Library folders that hold movies or shows.
func (h *hub) folders(ctx context.Context) ([]libraryFolder, error) {
	var out struct {
		Folders []libraryFolder `json:"library_folders"`
	}
	if err := h.get(ctx, "/api/v1/library-folders", &out); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(out.Folders, func(f libraryFolder) bool { return f.Kind == "artist" || f.Kind == "music" }), nil
}

// download is the title a download was taken for, and the Library folders of
// the versions it fills.
func (h *hub) download(ctx context.Context, id int64) (*info, error) {
	var list struct {
		Downloads []json.RawMessage `json:"downloads"`
	}
	if err := h.get(ctx, "/api/v1/downloads/view?limit=500", &list); err != nil {
		return nil, err
	}
	for _, raw := range list.Downloads {
		var row struct {
			ID      int64  `json:"id"`
			TitleID int64  `json:"title_id"`
			Version string `json:"version"`
		}
		if json.Unmarshal(raw, &row) != nil || row.ID != id || row.TitleID == 0 {
			continue
		}
		var t titleView
		if err := h.get(ctx, fmt.Sprintf("/api/v1/titles/%d", row.TitleID), &t); err != nil {
			return nil, err
		}
		out := h.describe(ctx, t)
		var rowInfo info
		if json.Unmarshal(raw, &rowInfo) == nil {
			out.Episodes = rowInfo.Episodes
		}
		for _, v := range t.Versions {
			if v.Folder != 0 && (row.Version == "" || row.Version == v.Label) {
				out.Folders = append(out.Folders, v.Folder)
			}
		}
		if len(out.Folders) == 0 && t.Folder != 0 {
			out.Folders = []int64{t.Folder}
		}
		if len(out.Folders) > 0 {
			return out, nil
		}
		// HolyArrs leaves the Library folders out of a title it shows a plugin;
		// the list of the title's files names them.
		_, versions, err := h.copies(ctx, row.TitleID)
		for _, v := range versions {
			if v.FolderID != 0 && (row.Version == "" || row.Version == v.Label) {
				out.Folders = append(out.Folders, v.FolderID)
			}
		}
		if err == nil && len(out.Folders) == 0 {
			err = errNoFolder
		}
		return out, err
	}
	return nil, fmt.Errorf("HolyArrs does not list download %d with a title", id)
}

// file is the title whose folder holds a Library file.
func (h *hub) file(ctx context.Context, src string) *info {
	h.mu.Lock()
	titles, fresh := h.titles, time.Since(h.titlesAt) < 5*time.Minute
	h.mu.Unlock()
	if !fresh {
		var out struct {
			Titles []titleView `json:"titles"`
		}
		if err := h.get(ctx, "/api/v1/titles", &out); err != nil {
			log.Printf("could not list the titles: %v", err)
			return nil
		}
		titles = out.Titles
		h.mu.Lock()
		h.titles, h.titlesAt = titles, time.Now()
		h.mu.Unlock()
	}
	where := filepath.ToSlash(src)
	var best titleView
	longest := 0
	for _, t := range titles {
		dirs := []string{t.FolderPath}
		for _, v := range t.Versions {
			dirs = append(dirs, v.FolderPath)
		}
		for _, dir := range dirs {
			dir = strings.TrimSuffix(filepath.ToSlash(dir), "/")
			if dir == "" || len(dir) <= longest {
				continue
			}
			if path.IsAbs(dir) && strings.HasPrefix(where, dir+"/") || !path.IsAbs(dir) && strings.Contains(where, "/"+dir+"/") {
				best, longest = t, len(dir)
			}
		}
	}
	if best.ID == 0 {
		var ok bool
		if best, ok = h.byFiles(ctx, src, titles); !ok {
			return nil
		}
	}
	return h.describe(ctx, best)
}

// byFiles finds a Library file's title where HolyArrs names no folders to a
// plugin: of the titles whose name is in the file's path, the one that lists
// the file.
func (h *hub) byFiles(ctx context.Context, src string, titles []titleView) (titleView, bool) {
	folders, err := h.folders(ctx)
	if err != nil {
		return titleView{}, false
	}
	for _, folder := range folders {
		if folder.Path == "" || !within(folder.Path, src) {
			continue
		}
		rel, err := filepath.Rel(folder.Path, src)
		if err != nil {
			continue
		}
		at := " " + plainName(rel) + " "
		var named []titleView
		for _, t := range titles {
			if name := plainName(t.Name); name != "" && strings.Contains(at, " "+name+" ") {
				named = append(named, t)
			}
		}
		// The longest name first, and only a few are asked.
		slices.SortStableFunc(named, func(a, b titleView) int { return len(b.Name) - len(a.Name) })
		for _, t := range named[:min(len(named), 5)] {
			files, _, err := h.copies(ctx, t.ID)
			if err == nil && slices.ContainsFunc(files, func(f libFile) bool {
				return filepath.Join(folder.Path, filepath.FromSlash(f.RelativePath)) == filepath.Clean(src)
			}) {
				return t, true
			}
		}
	}
	return titleView{}, false
}

func (h *hub) describe(ctx context.Context, t titleView) *info {
	out := &info{TitleID: t.ID, Name: t.Name, Year: t.Year, Overview: t.Overview}
	if len(t.Artwork) > 0 {
		out.Poster = h.poster(ctx, t.ID, t.Artwork[0])
	}
	return out
}

// ended says which downloads HolyArrs is finished with: imported, held for a
// person, failed or gone from its list. Nil when it could not be asked.
func (h *hub) ended(ctx context.Context) func(id int64) bool {
	var list struct {
		Downloads []struct {
			ID    int64  `json:"id"`
			Phase string `json:"phase"`
		} `json:"downloads"`
	}
	if err := h.get(ctx, "/api/v1/downloads/view?limit=500", &list); err != nil {
		log.Printf("could not list the downloads: %v", err)
		return nil
	}
	phases := map[int64]string{}
	for _, d := range list.Downloads {
		phases[d.ID] = d.Phase
	}
	return func(id int64) bool {
		phase, listed := phases[id]
		switch phase {
		case "done", "needs_a_decision", "import_refused", "failed", "removed", "vanished":
			return true
		}
		// An empty list says nothing about one download.
		return !listed && len(phases) > 0
	}
}

const posterMax = 3 << 20

// poster keeps a title's poster and says the name the page loads it by.
func (h *hub) poster(ctx context.Context, id int64, address string) string {
	var ask string
	switch {
	case strings.HasPrefix(address, "/api/v1/artwork/"):
		ask = address
	case strings.HasPrefix(address, "https://image.tmdb.org/t/p/"):
		ask = "/api/v1/artwork/tmdb/w342/" + url.PathEscape(path.Base(address))
	default:
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, raw, err := h.c.read(ctx, http.MethodGet, ask, nil, posterMax+1)
	if err != nil || len(raw) == 0 || len(raw) > posterMax {
		return ""
	}
	ext := map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp"}[http.DetectContentType(raw)]
	if ext == "" {
		return ""
	}
	name := fmt.Sprintf("art-%d%s", id, ext)
	if err := os.MkdirAll(h.art, 0o700); err != nil {
		return ""
	}
	if err := os.WriteFile(filepath.Join(h.art, name), raw, 0o600); err != nil {
		return ""
	}
	return name
}
