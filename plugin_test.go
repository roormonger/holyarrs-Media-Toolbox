package main

import (
	"github.com/roormonger/holyarrs-Media-Toolbox/internal/config"
	"io/fs"

	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// sample makes a two second video with one stereo track.
func sample(t *testing.T, path, codec string) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg on this machine")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("ffmpeg", "-y", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=24:duration=2",
		"-f", "lavfi", "-i", "sine=duration=2",
		"-c:v", codec, "-preset", "ultrafast", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-ac", "2", "-metadata:s:a:0", "language=eng", path).CombinedOutput()
	if err != nil {
		t.Skipf("cannot make a %s sample: %s", codec, out)
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func testSettings(extra map[string]string) settings {
	values := map[string]string{}
	for k, v := range extra {
		values[k] = v
	}
	return readSettings(func(k string) string { return values[strings.TrimPrefix(k, "HOLYARRS_PLUGIN_SETTING_")] })
}

type rig struct {
	q       *jobs
	s       *site
	folders map[string]string
}

// quick is a profile that encodes on the processor, fast enough for a test.
func quick() Profile {
	p := defaultProfile()
	p.ID, p.Encoder, p.Quality, p.Verify = 1, "libx265", 35, "sample"
	return p
}

func newRig(t *testing.T, extra map[string]string) *rig {
	t.Helper()
	dir := t.TempDir()
	folders := map[string]string{"downloads": filepath.Join(dir, "downloads"), "folder 1": filepath.Join(dir, "movies"), "folder 2": filepath.Join(dir, "out")}
	for _, p := range folders {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tools, err := loadTools()
	if err != nil {
		t.Fatal(err)
	}
	saved, err := openProfiles(filepath.Join(dir, "profiles.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := saved.put(quick()); err != nil {
		t.Fatal(err)
	}
	q := newJobs(tools, testSettings(extra), folders, saved, filepath.Join(dir, "jobs.json"))
	q.keep(openPrefs(filepath.Join(dir, "settings.json"), func(name string) string {
		return extra[strings.TrimPrefix(name, "HOLYARRS_PLUGIN_SETTING_")]
	}))
	// New downloads are only worked on by an auto job.
	q.rules.put(Rule{Name: "All", Type: ruleAuto, Enabled: true, Profile: 1})
	return &rig{q: q, folders: folders, s: &site{q: q, roots: []root{
		{Name: "folder 1", Path: folders["folder 1"], Write: true}, {Name: "downloads", Path: folders["downloads"], Write: true},
		{Name: "folder 2", Path: folders["folder 2"], Write: true},
	}}}
}

// work runs every queued job to its end.
func (r *rig) work(t *testing.T) {
	t.Helper()
	for {
		j, ctx := r.q.take(context.Background())
		if j == nil {
			return
		}
		r.q.process(ctx, j)
		r.q.settleAll(context.Background())
	}
}

func ask(id int64, folder string, paths ...string) checkJob {
	in := checkJob{DownloadID: id, Kind: "show", Title: "Show"}
	in.ImportFiles = []fileRef{}
	for _, p := range paths {
		in.ImportFiles = append(in.ImportFiles, fileRef{folder, p})
	}
	return in
}

func TestDownloadIsReplaced(t *testing.T) {
	r := newRig(t, nil)
	down := r.folders["downloads"]
	sample(t, filepath.Join(down, "Show.S01.x264-GRP", "Show.S01E01.x264-GRP.mkv"), "libx264")
	sample(t, filepath.Join(down, "Show.S01.x264-GRP", "Show.S01E02.x265-GRP.mkv"), "libx265")
	write(t, filepath.Join(down, "Show.S01.x264-GRP", "Show.S01E01.x264-GRP.eng.srt"), "subs")
	in := ask(7, "downloads", "Show.S01.x264-GRP/Show.S01E01.x264-GRP.mkv", "Show.S01.x264-GRP/Show.S01E02.x265-GRP.mkv",
		"Show.S01.x264-GRP/Show.S01E01.x264-GRP.eng.srt", "Show.S01.x264-GRP/never-fetched.nfo")

	if a := r.q.check(context.Background(), in); a.Answer != "wait" {
		t.Fatalf("first answer %+v", a)
	}
	r.work(t)
	a := r.q.check(context.Background(), in)
	if a.Answer != "replace" || a.Folder != "downloads" {
		t.Fatalf("answer after the work %+v: %+v", a, r.q.snapshot()[0])
	}
	got := filepath.Join(down, a.Path, "Show.S01.x264-GRP")
	for _, name := range []string{"Show.S01E01.x265-GRP.mkv", "Show.S01E02.x265-GRP.mkv", "Show.S01E01.x265-GRP.eng.srt"} {
		if !exists(filepath.Join(got, name)) {
			t.Errorf("%s is missing from the replacement", name)
		}
	}
	if exists(filepath.Join(got, "Show.S01E01.x264-GRP.mkv")) {
		t.Error("the replaced source was handed back too")
	}
	if !exists(filepath.Join(down, "Show.S01.x264-GRP", "Show.S01E01.x264-GRP.mkv")) {
		t.Error("the download was changed")
	}

	// The list outlives a restart, and the answer with it.
	again := newJobs(r.q.tools, r.q.set, r.folders, r.q.profiles, r.q.state)
	if b := again.check(context.Background(), in); b.Path != a.Path {
		t.Errorf("after a restart %+v", b)
	}

	// HolyArrs moved the videos into the Library: the leftovers go.
	_ = os.Remove(filepath.Join(got, "Show.S01E01.x265-GRP.mkv"))
	r.q.sweep(time.Now().Add(time.Hour))
	if exists(filepath.Join(down, a.Path)) {
		t.Error("the replacement was not removed")
	}
}

func TestNothingToDoPasses(t *testing.T) {
	r := newRig(t, nil)
	sample(t, filepath.Join(r.folders["downloads"], "Film.x265.mkv"), "libx265")
	if a := r.q.check(context.Background(), ask(1, "downloads", "Film.x265.mkv")); a.Answer != "pass" {
		t.Fatalf("%+v: %+v", a, r.q.snapshot())
	}
}

func TestPassWithoutAnAutoJob(t *testing.T) {
	r := newRig(t, nil)
	r.q.rules.change(1, func(x *Rule) { x.Enabled = false })
	if a := r.q.check(context.Background(), ask(1, "downloads", "x.mkv")); a.Answer != "pass" || len(r.q.snapshot()) != 0 {
		t.Fatalf("%+v", a)
	}
}

func TestUnreadableFile(t *testing.T) {
	for setting, want := range map[string]string{"import the original": "pass", "hold for review": "review"} {
		r := newRig(t, map[string]string{"ON_FAILURE": setting})
		write(t, filepath.Join(r.folders["downloads"], "broken.mkv"), "not a video")
		if _, err := exec.LookPath("ffprobe"); err != nil {
			t.Skip("no ffprobe")
		}
		if a := r.q.check(context.Background(), ask(1, "downloads", "broken.mkv")); a.Answer != want {
			t.Errorf("%s: %+v", setting, a)
		}
	}
}

func TestManualReplaceAndSave(t *testing.T) {
	r := newRig(t, nil)
	movies := r.folders["folder 1"]
	src := filepath.Join(movies, "Film (2020)", "Film.2020.x264.mp4")
	sample(t, src, "libx264")
	second := filepath.Join(movies, "Other", "Other.x264.mkv")
	sample(t, second, "libx264")

	r.q.addManual(second, quick(), false, r.folders["folder 2"])
	r.work(t)
	if !exists(filepath.Join(r.folders["folder 2"], "Other.x265.mkv")) || !exists(second) {
		t.Fatalf("save: %+v", r.q.snapshot()[0])
	}

	r.q.addManual(src, quick(), true, "")
	r.work(t)
	if exists(src) || !exists(filepath.Join(movies, "Film (2020)", "Film.2020.x264.mkv")) {
		t.Fatalf("replace keeps the name: %+v", r.q.snapshot()[0])
	}
}

func TestPages(t *testing.T) {
	r := newRig(t, nil)
	sample(t, filepath.Join(r.folders["folder 1"], "Film", "Film.x264.mkv"), "libx264")
	sample(t, filepath.Join(r.folders["downloads"], "Down.x264.mkv"), "libx264")
	get := func(name string) string {
		t.Helper()
		code, body := r.s.file(context.Background(), name)
		if code != 200 {
			t.Fatalf("%s: %d", name, code)
		}
		return string(body)
	}
	follow := func(page, text string) string {
		t.Helper()
		m := regexp.MustCompile(`<a [^>]*href="([^"]+)">` + regexp.QuoteMeta(text)).FindStringSubmatch(page)
		if m == nil {
			t.Fatalf("no link %q in %s", text, page)
		}
		return get(m[1])
	}

	page := follow(get("jobs.html"), "Run a file now")
	page = follow(follow(follow(page, r.folders["folder 1"]), "Film/"), "Film.x264.mkv")
	if !strings.Contains(page, "Replace the original") {
		t.Fatal("a library file offers no replace")
	}
	follow(follow(page, "Replace the original"), "Start: replace the original")
	if n := len(r.q.snapshot()); n != 1 {
		t.Fatalf("%d jobs", n)
	}

	down := follow(follow(follow(get("jobs.html"), "Run a file now"), r.folders["downloads"]), "Down.x264.mkv")
	follow(follow(follow(down, "Save to a folder"), r.folders["folder 1"]), "Start: save in this folder")
	if n := len(r.q.snapshot()); n != 2 {
		t.Fatalf("%d jobs", n)
	}
	if code, _ := r.s.file(context.Background(), "../etc/passwd"); code != 404 {
		t.Error("odd names are refused")
	}
}

func TestSaveSaysWhenNothingIsWritable(t *testing.T) {
	saved, err := openProfiles(filepath.Join(t.TempDir(), "profiles.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := &site{q: &jobs{profiles: saved}, roots: []root{{Name: "downloads", Path: t.TempDir()}}}
	id := s.id(s.roots[0].Path)
	_, body := s.file(context.Background(), fmt.Sprintf("dest-%d-1.html", id))
	if !strings.Contains(string(body), "There is no folder to save to") {
		t.Fatalf("no explanation: %s", body)
	}
}

func TestStartLeavesTheOwnersFilesAlone(t *testing.T) {
	work := t.TempDir()
	mine := filepath.Join(work, "tmp", "mine.txt")
	stale := filepath.Join(work, workDir, "tmp", "1", "half.mkv")
	for _, p := range []string{mine, stale} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	newJobs(nil, settings{}, map[string]string{"downloads": work}, nil, filepath.Join(t.TempDir(), "jobs.json"))
	if !exists(mine) {
		t.Fatal("deleted a file of the owner's")
	}
	if exists(stale) {
		t.Fatal("kept a half written file")
	}
}

func TestFoldersAreReadByName(t *testing.T) {
	env := map[string]string{"HOLYARRS_PLUGIN_FOLDER_DOWNLOADS": "/downloads", "HOLYARRS_PLUGIN_FOLDER_FOLDER_7": "/media/tv"}
	byName, roots := folders(func(k string) string { return env[k] })
	if byName["downloads"] == "" || byName["folder 7"] == "" || len(roots) != 2 || !roots[1].Write {
		t.Fatalf("%v %v", byName, roots)
	}
}

// pack is what the profile page's script does with the form's values.
func pack(t *testing.T, values map[string]string) string {
	t.Helper()
	raw, err := json.Marshal(values)
	if err != nil {
		t.Fatal(err)
	}
	return "store." + base64.RawURLEncoding.EncodeToString(raw) + ".html"
}

func TestProfilesAreMadeOnThePage(t *testing.T) {
	r := newRig(t, nil)
	get := func(name string) string {
		t.Helper()
		code, body := r.s.file(context.Background(), name)
		if code != 200 {
			t.Fatalf("%s: %d", name, code)
		}
		return string(body)
	}
	if page := get("edit-0.html"); !strings.Contains(page, `name="folder"`) {
		t.Fatal("no editor")
	}
	values := map[string]string{"id": "0", "name": "Small", "folder": "folder 2", "encoder": "libx264", "quality": "28",
		"max_height": "720", "reencode_above": "", "hdr": "keep", "container": "mp4", "languages": "eng", "keep_other_audio": "true",
		"add_stereo": "false", "drop_commentary": "false", "subtitles": "none", "verify": "sample"}
	get(pack(t, values))
	all, auto := r.q.profiles.all()
	if len(all) != 2 || all[1].Name != "Small" || all[1].MaxHeight != 720 || all[1].Folder != "folder 2" || auto != 1 {
		t.Fatalf("%+v auto %d", all, auto)
	}

	values["name"], values["languages"] = "Broken", "english"
	if page := get(pack(t, values)); !strings.Contains(page, "not a language code") || !strings.Contains(page, `value="Broken"`) {
		t.Fatalf("no reason, or the typed values are lost: %s", page)
	}

	get("use-2.html")
	again, err := openProfiles(r.q.profiles.path)
	if err != nil {
		t.Fatal(err)
	}
	if again.automatic().Name != "Small" {
		t.Fatalf("after a restart %+v", again.automatic())
	}
	get("removeyes-2.html")
	if all, auto := r.q.profiles.all(); len(all) != 1 || auto != 1 {
		t.Fatalf("%+v auto %d", all, auto)
	}
	if page := get("removeyes-1.html"); !strings.Contains(page, "cannot be removed") {
		t.Fatal("removed the last profile")
	}
}

func TestProfileWorkingFolderIsUsed(t *testing.T) {
	r := newRig(t, nil)
	p := quick()
	p.Folder = "folder 2"
	if err := r.q.profiles.put(p); err != nil {
		t.Fatal(err)
	}
	down := r.folders["downloads"]
	sample(t, filepath.Join(down, "Film.x264.mkv"), "libx264")
	in := ask(3, "downloads", "Film.x264.mkv")
	if a := r.q.check(context.Background(), in); a.Answer != "wait" {
		t.Fatalf("%+v", a)
	}
	r.work(t)
	a := r.q.check(context.Background(), in)
	if a.Answer != "replace" || a.Folder != "folder 2" || !exists(filepath.Join(r.folders["folder 2"], filepath.FromSlash(a.Path), "Film.x265.mkv")) {
		t.Fatalf("%+v: %+v", a, r.q.snapshot()[0])
	}
}

func TestVideoChoicesFollowTheEncoder(t *testing.T) {
	for _, e := range config.Encoders {
		for _, mode := range e.Modes {
			p := defaultProfile()
			p.Encoder, p.RateControl, p.Quality = e.ID, mode, e.DefaultQuality
			cfg, err := p.config()
			if err != nil {
				t.Fatalf("%s %s: %v", e.ID, mode, err)
			}
			if v := cfg.Video; !e.TenBit && v.HDRMode != "tonemap" || mode == config.RateBitrate && v.BitrateK != defaultBitrateK {
				t.Fatalf("%s %s: %+v", e.ID, mode, v)
			}
		}
	}

	r := newRig(t, nil)
	values := map[string]string{"id": "0", "name": "Film", "folder": "downloads", "encoder": "libx264", "rate_control": "bitrate",
		"bitrate_k": "6000", "preset": "slow", "tune": "grain", "aq": "true", "existing": "skip", "tonemapper": "mobius",
		"crop_bars": "true", "deinterlace": "true", "ten_bit_sdr": "true", "hdr": "tonemap", "container": "mkv",
		"languages": "eng", "subtitles": "keep", "verify": "full", "keep_other_audio": "true"}
	r.s.file(context.Background(), pack(t, values))
	all, _ := r.q.profiles.all()
	if len(all) != 2 {
		t.Fatalf("%+v", all)
	}
	// H.264 on the processor has no adaptive quantization and no 10-bit.
	p := all[1]
	if p.AQ || p.TenBitSDR || p.Tune != "grain" || p.BitrateK != 6000 || p.Existing != "skip" || p.Tonemapper != "mobius" || !p.CropBars || !p.Deinterlace {
		t.Fatalf("%+v", p)
	}
	_, body := r.s.file(context.Background(), "edit-2.html")
	for _, want := range []string{`value="slow" selected`, `value="grain" selected`, `value="bitrate" selected`, `value="6000"`, `id="aq" class="check" hidden`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("the editor lost %s", want)
		}
	}
}

func TestTracksAndFileChoices(t *testing.T) {
	r := newRig(t, nil)
	tracks := `[{"layout":"5.1","codec":"ac3","bitrateK":448,"default":true},{"layout":"stereo","codec":"aac","bitrateK":0,"title":"Night","normalize":true}]`
	values := map[string]string{"id": "0", "name": "Tracks", "folder": "downloads", "encoder": "libx265", "file_types": ".MKV, mp4",
		"languages": "eng, jpn", "keep_all": "false", "tracks": tracks, "keep_other_audio": "false", "subtitles": "keep",
		"verify": "off", "if_larger": "keep", "larger_limit": "10", "fix_timestamps": "true", "drop_chapters": "true", "container": "mkv"}
	r.s.file(context.Background(), pack(t, values))
	all, _ := r.q.profiles.all()
	if len(all) != 2 {
		t.Fatalf("%+v", all)
	}
	cfg, err := all[1].config()
	if err != nil {
		t.Fatal(err)
	}
	a := cfg.Audio.Tracks
	if len(a) != 2 || a[0].Layout != "5.1" || a[1].Title != "Night" || !a[1].Normalize || cfg.Audio.KeepOthers ||
		cfg.Audio.Languages.KeepAllIfNoMatch || !slices.Equal(cfg.Audio.Languages.Keep, []string{"eng", "jpn"}) ||
		!slices.Equal(cfg.Files.Extensions, []string{"mkv", "mp4"}) || cfg.Verify.IfLarger != "keep" || cfg.Verify.LargerLimit != 10 ||
		!cfg.Tidy.FixTimestamps || !cfg.Tidy.DropChapters {
		t.Fatalf("%+v", cfg)
	}
	if wanted("Film.avi", cfg.Files.Extensions) || !wanted("Film.MKV", cfg.Files.Extensions) || wanted("Film-sample.mkv", cfg.Files.Extensions) {
		t.Fatal("wrong files picked")
	}
	_, body := r.s.file(context.Background(), "edit-2.html")
	for _, want := range []string{`value="mkv,mp4"`, `"layout":"5.1"`, `value="keep" selected`, `value="10"`} {
		if !strings.Contains(strings.ReplaceAll(string(body), `.MKV, mp4`, `mkv,mp4`), want) {
			t.Errorf("the editor lost %s", want)
		}
	}
}

// A profile saved before the track list keeps its stereo choice.
func TestOlderProfilesKeepTheirTracks(t *testing.T) {
	old := Profile{Encoder: "libx265", Languages: "eng", Subtitles: "keep", Verify: "full", Container: "mkv", AddStereo: true}
	cfg, err := old.config()
	if err != nil || len(cfg.Audio.Tracks) != 1 || !cfg.Audio.Languages.KeepAllIfNoMatch || cfg.Verify.IfLarger != "original" {
		t.Fatalf("%v %+v", err, cfg)
	}
}

// A HolyArrs that does not say what it imports, or has nothing to import,
// gets no work done on the download.
func TestPassWithoutImportFiles(t *testing.T) {
	r := newRig(t, nil)
	sample(t, filepath.Join(r.folders["downloads"], "Film.x264.mkv"), "libx264")
	old := ask(1, "downloads", "Film.x264.mkv")
	old.ImportFiles = nil
	for _, in := range []checkJob{old, ask(2, "downloads")} {
		if a := r.q.check(context.Background(), in); a.Answer != "pass" || len(r.q.snapshot()) != 0 {
			t.Fatalf("%+v", a)
		}
	}
}

// Only the listed episode of a season pack is made and handed back.
func TestOnlyListedFilesAreWorkedOn(t *testing.T) {
	r := newRig(t, nil)
	pack := filepath.Join(r.folders["downloads"], "Show.S01.x264-GRP")
	for _, e := range []string{"E01", "E02", "E03"} {
		sample(t, filepath.Join(pack, "Show.S01"+e+".x264-GRP.mkv"), "libx264")
		write(t, filepath.Join(pack, "Show.S01"+e+".x264-GRP.eng.srt"), "subs")
	}
	write(t, filepath.Join(pack, "Subs", "Show.S01E02.x264-GRP", "2_English.srt"), "subs")
	in := ask(9, "downloads", "Show.S01.x264-GRP/Show.S01E02.x264-GRP.mkv", "Show.S01.x264-GRP/Show.S01E02.x264-GRP.eng.srt",
		"Show.S01.x264-GRP/Subs/Show.S01E02.x264-GRP/2_English.srt")
	r.q.check(context.Background(), in)
	r.work(t)
	a := r.q.check(context.Background(), in)
	if a.Answer != "replace" {
		t.Fatalf("%+v: %+v", a, r.q.snapshot()[0])
	}
	var got []string
	root := filepath.Join(r.folders["downloads"], a.Path)
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(root, p)
			got = append(got, filepath.ToSlash(rel))
		}
		return nil
	})
	want := []string{"Show.S01.x264-GRP/Show.S01E02.x265-GRP.eng.srt", "Show.S01.x264-GRP/Show.S01E02.x265-GRP.mkv",
		"Show.S01.x264-GRP/Subs/Show.S01E02.x265-GRP/2_English.srt"}
	if !slices.Equal(got, want) {
		t.Fatalf("handed back %v", got)
	}
}

// Slow reading is answered with wait, and the work still follows.
func TestSlowLookAnswersWait(t *testing.T) {
	defer func(old time.Duration) { lookWait = old }(lookWait)
	lookWait = 0
	r := newRig(t, nil)
	sample(t, filepath.Join(r.folders["downloads"], "Film.x264.mkv"), "libx264")
	in := ask(5, "downloads", "Film.x264.mkv")
	if a := r.q.check(context.Background(), in); a.Answer != "wait" {
		t.Fatalf("%+v", a)
	}
	for end := time.Now().Add(20 * time.Second); len(r.q.snapshot()) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never queued")
		}
	}
	r.work(t)
	if a := r.q.check(context.Background(), in); a.Answer != "replace" {
		t.Fatalf("%+v", a)
	}
}

// A replacement HolyArrs never asks for is removed in the end.
func TestUnaskedReplacementIsRemoved(t *testing.T) {
	r := newRig(t, nil)
	sample(t, filepath.Join(r.folders["downloads"], "Film.x264.mkv"), "libx264")
	r.q.check(context.Background(), ask(6, "downloads", "Film.x264.mkv"))
	r.work(t)
	ready := filepath.Join(r.folders["downloads"], filepath.FromSlash(r.q.snapshot()[0].Ready))
	r.q.sweep(time.Now().Add(time.Hour))
	if !exists(ready) {
		t.Fatal("removed too soon")
	}
	r.q.sweep(time.Now().Add(unaskedMax + time.Hour))
	if exists(ready) {
		t.Fatal("left behind")
	}
}

func TestDashboardUpdatesItself(t *testing.T) {
	r := newRig(t, nil)
	r.q.add(&Job{Title: "Running.mkv", State: stateRunning, Progress: 0.4})
	page := func(name string) string {
		t.Helper()
		code, body := r.s.file(context.Background(), name)
		if code != 200 {
			t.Fatalf("%s: %d", name, code)
		}
		return string(body)
	}

	// The page loads a script for new numbers instead of reloading itself.
	html := page("index.html")
	if strings.Contains(html, "http-equiv=\"refresh\"") || !strings.Contains(html, `data-live="queue"`) || !strings.Contains(html, "'live.js'") {
		t.Fatal("the dashboard should update through live.js")
	}
	if !strings.Contains(html, "prefers-reduced-motion") || !strings.Contains(html, ".recent:focus-within") {
		t.Fatal("the recent cards should turn by themselves and stop while they are being used")
	}
	if !strings.Contains(page("show-movie.html"), "'live-' + key + '.js'") || !strings.Contains(page("show-movie.html"), `const key = "movie"`) {
		t.Fatal("a filtered table should ask for its own script")
	}

	// The script is a call with the new HTML of each part.
	var got struct {
		Busy  bool              `json:"busy"`
		Parts map[string]string `json:"parts"`
	}
	script := page("live.js")
	call, ok := strings.CutPrefix(script, "window.live(")
	if !ok || json.Unmarshal([]byte(strings.TrimSuffix(call, ")")), &got) != nil {
		t.Fatalf("not a call to live: %.80s", script)
	}
	if !got.Busy || len(got.Parts) != len(liveParts) {
		t.Fatalf("busy %v, %d parts", got.Busy, len(got.Parts))
	}
	if !strings.Contains(got.Parts["queue"], "Running.mkv") || !strings.Contains(got.Parts["queue"], `value="40"`) {
		t.Fatalf("the queue part lacks the running job: %s", got.Parts["queue"])
	}

	// Progress shows in the next call, and the finished job moves to the table.
	r.q.mu.Lock()
	r.q.list[0].Progress = 0.9
	r.q.mu.Unlock()
	if !strings.Contains(page("live.js"), `value=\"90\"`) {
		t.Error("new progress should be in the next script")
	}
	r.q.mu.Lock()
	r.q.list[0].State, r.q.list[0].Finished = stateDone, time.Now()
	r.q.mu.Unlock()
	script = page("live-movie.js")
	call, _ = strings.CutPrefix(script, "window.live(")
	if err := json.Unmarshal([]byte(strings.TrimSuffix(call, ")")), &got); err != nil || got.Busy || strings.Contains(got.Parts["queue"], "Running.mkv") {
		t.Fatalf("a finished job should leave the queue: %v busy=%v", err, got.Busy)
	}
	if code, _ := r.s.file(context.Background(), "other.js"); code != 404 {
		t.Error("only the live scripts exist")
	}
}

// A pack is worked on one video at a time, each with its own job and log, and
// HolyArrs hears of it once, when the last one ends.
func TestPackIsSplitIntoEpisodes(t *testing.T) {
	r := newRig(t, nil)
	r.q.set.AtOnce = 2
	down := r.folders["downloads"]
	dir := filepath.Join(down, "Show.S01.x264-GRP")
	sample(t, filepath.Join(dir, "Show.S01E01.x264-GRP.mkv"), "libx264")
	sample(t, filepath.Join(dir, "Show.S01E02.x264-GRP.mkv"), "libx264")
	write(t, filepath.Join(dir, "Show.S01E01.x264-GRP.eng.srt"), "subs")
	in := ask(8, "downloads", "Show.S01.x264-GRP/Show.S01E01.x264-GRP.mkv", "Show.S01.x264-GRP/Show.S01E02.x264-GRP.mkv",
		"Show.S01.x264-GRP/Show.S01E01.x264-GRP.eng.srt")
	if a := r.q.check(context.Background(), in); a.Answer != "wait" {
		t.Fatalf("first answer %+v", a)
	}
	parts := 0
	for _, j := range r.q.snapshot() {
		if j.Parent != 0 {
			parts++
		}
	}
	if parts != 2 {
		t.Fatalf("%d episode jobs", parts)
	}

	// Two at once: both are taken before either ends.
	a, _ := r.q.take(context.Background())
	b, _ := r.q.take(context.Background())
	if a == nil || b == nil || a.Part == b.Part {
		t.Fatalf("episodes did not run side by side: %v %v", a, b)
	}
	r.q.stop(a.ID)
	r.q.stop(b.ID)
	r.q.settleAll(context.Background())
	if c := r.q.check(context.Background(), in); c.Answer != "pass" {
		t.Fatalf("a cancelled pack should be left alone: %+v", c)
	}
}

func TestPackIsHandedBackWhole(t *testing.T) {
	r := newRig(t, nil)
	down := r.folders["downloads"]
	dir := filepath.Join(down, "Show.S01.x264-GRP")
	sample(t, filepath.Join(dir, "Show.S01E01.x264-GRP.mkv"), "libx264")
	sample(t, filepath.Join(dir, "Show.S01E02.x264-GRP.mkv"), "libx264")
	write(t, filepath.Join(dir, "Show.S01E01.x264-GRP.eng.srt"), "subs")
	in := ask(9, "downloads", "Show.S01.x264-GRP/Show.S01E01.x264-GRP.mkv", "Show.S01.x264-GRP/Show.S01E02.x264-GRP.mkv",
		"Show.S01.x264-GRP/Show.S01E01.x264-GRP.eng.srt")
	r.q.check(context.Background(), in)
	r.work(t)
	a := r.q.check(context.Background(), in)
	if a.Answer != "replace" {
		t.Fatalf("%+v: %+v", a, r.q.snapshot())
	}
	got := filepath.Join(down, a.Path, "Show.S01.x264-GRP")
	for _, name := range []string{"Show.S01E01.x265-GRP.mkv", "Show.S01E02.x265-GRP.mkv", "Show.S01E01.x265-GRP.eng.srt"} {
		if !exists(filepath.Join(got, name)) {
			t.Errorf("%s is missing from the replacement", name)
		}
	}
	logs := 0
	for _, j := range r.q.snapshot() {
		if j.Parent != 0 && len(j.Results) == 1 && j.State == stateDone {
			logs++
		}
	}
	if logs != 2 || r.q.stats.snapshot().Files != 2 {
		t.Errorf("%d episodes recorded, %d in the totals", logs, r.q.stats.snapshot().Files)
	}
	// Clearing leaves the episodes while HolyArrs has yet to take the files.
	r.q.forget(0)
	if len(r.q.snapshot()) != 3 {
		t.Errorf("%d jobs left", len(r.q.snapshot()))
	}
}
