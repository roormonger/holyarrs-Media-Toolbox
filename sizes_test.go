package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// Shows come before movies, with only the files that are on disk.
func TestSizesListsShowsAndMovies(t *testing.T) {
	arr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		switch r.URL.Path {
		case "/api/v1/library-folders":
			answer(map[string]any{"library_folders": []map[string]any{
				{"id": 1, "kind": "movie", "label": "Films"}, {"id": 2, "kind": "show", "label": "TV shows"}, {"id": 5, "kind": "artist", "label": "Music"}}})
		case "/api/v1/titles":
			answer(map[string]any{"titles": []map[string]any{
				{"id": 3, "kind": "show", "name": "Broken"}, {"id": 1, "kind": "movie", "name": "Film"}, {"id": 4, "kind": "artist", "name": "Band"},
				{"id": 2, "kind": "show", "name": "Show", "year": 2020}}})
		case "/api/v1/titles/2/copies":
			answer(map[string]any{"versions": []map[string]any{{"id": 4, "library_folder_id": 2}}, "files": []map[string]any{
				{"ID": 7, "RelativePath": "Show (2020)/Season 01/S01E01.mkv", "Size": 100, "State": "present"},
				{"ID": 8, "RelativePath": "Show (2020)/Season 01/S01E02.mkv", "Size": 100, "State": "missing"}}})
		case "/api/v1/titles/1/copies":
			answer(map[string]any{"files": []map[string]any{{"ID": 9, "RelativePath": "Film/Film.mkv", "Size": 5, "State": "present"}}})
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer arr.Close()
	s := &site{q: &jobs{hub: &hub{c: &client{target: arr.URL, http: arr.Client()}}}}
	// The page must carry the loader it asks for the shows with.
	if status, page := (&site{q: s.q}).render(view{Title: "Largest files", Tab: "sizes", Sizes: true}); status != http.StatusOK || !strings.Contains(string(page), "const FX =") {
		t.Fatalf("page: %d", status)
	}
	_, raw := s.sizesRequest(context.Background(), "0")
	body, ok := strings.CutPrefix(string(raw), "window.sizes(")
	var got sizeAnswer
	if !ok || json.Unmarshal([]byte(strings.TrimSuffix(body, ")")), &got) != nil {
		t.Fatalf("answer: %s", raw)
	}
	if got.Total != 3 || got.Next != 3 || got.Failed != 1 || len(got.Titles) != 2 ||
		got.Titles[0].Name != "Show (2020)" || len(got.Titles[0].Files) != 1 || got.Titles[0].Files[0].Name != "S01E01.mkv" || !got.Titles[1].Movie ||
		len(got.Libraries) != 2 || got.Libraries[0].Name != "TV shows" || got.Libraries[1].Name != "Films" || got.Titles[0].Files[0].Library != 2 {
		t.Fatalf("got %+v", got)
	}
}

// A long list is answered in parts, none of them near what HolyArrs turns down.
func TestSizesAnswerInParts(t *testing.T) {
	arr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		switch r.URL.Path {
		case "/api/v1/library-folders":
			answer(map[string]any{"library_folders": []any{}})
		case "/api/v1/titles":
			var l []map[string]any
			for i := 1; i <= 8; i++ {
				l = append(l, map[string]any{"id": i, "kind": "show"})
			}
			answer(map[string]any{"titles": l})
		default:
			files := make([]map[string]any, sizesMostFiles/2)
			for i := range files {
				files[i] = map[string]any{"ID": i, "State": "present"}
			}
			answer(map[string]any{"files": files})
		}
	}))
	defer arr.Close()
	s := &site{q: &jobs{hub: &hub{c: &client{target: arr.URL, http: arr.Client()}}}}
	seen := map[int64]bool{}
	for from, asks := 0, 0; from < 8; asks++ {
		_, raw := s.sizesRequest(context.Background(), strconv.Itoa(from))
		var got sizeAnswer
		if err := json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(string(raw), "window.sizes("), ")")), &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Titles) != 2 || got.Next != from+2 || asks > 4 {
			t.Fatalf("from %d: %d titles, next %d", from, len(got.Titles), got.Next)
		}
		for _, title := range got.Titles {
			seen[title.ID] = true
		}
		from = got.Next
	}
	if len(seen) != 8 {
		t.Fatalf("listed %d of 8", len(seen))
	}
}
