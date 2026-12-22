package main

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/roormonger/holyarrs-Media-Transcoder/internal/config"
)

// card is one profile on the list.
type card struct {
	Title, Tag, Text string
	Links            []link
}

type option struct {
	Value, Label string
	On           bool
	Kind         string // a Library folder's media type
}

// form is the profile editor's fields. Which video choices show depends on the
// encoder, so the page's script gets the encoder list too.
type form struct {
	P        Profile
	Info     config.Encoder // the profile's encoder
	Codec    string
	Quality  int
	Bitrate  int
	Reencode int
	Catalog  []config.Encoder
	Folders  []option
	Encoders []option
	Modes    []option
	Presets  []option
	Tunes    []option
	Existing []option
	Heights  []option
	HDR      []option
	Curves   []option
	Formats  []option
	Subs     []option
	Checks   []option
	Larger   []option
	// The subtitle choices, with what an older profile means filled in.
	SubLanguages   string
	SubKeepAll     bool
	SubDefaults    []option
	Externals      []option
	SubDefaultLang string
	Types          string
	Tracks         []config.AudioTrack
}

// formTmpl draws the editor, after Balun's. The script hands the values to the
// plugin in the name of the page it opens, as this page may not send them any
// other way.
const formTmpl = `{{define "form"}}<form id="profile" onsubmit="return false">
<input type="hidden" name="id" value="{{.P.ID}}">
<fieldset><legend>Profile</legend>
<label>Name<input type="text" name="name" maxlength="40" value="{{.P.Name}}"></label>
<label>Working folder<select name="folder">{{template "options" .Folders}}</select><span>Files are made in a .transcode folder inside it.</span></label>
</fieldset>
<fieldset id="video-options"><legend>Video</legend>
<label class="check all"><input type="checkbox" name="process_video"{{if not .P.CopyVideo}} checked{{end}}> Process video<span>Off copies the video as it is.</span></label>
<label class="wide">Video encoder<select name="encoder">{{template "options" .Encoders}}</select><span id="encoder-hint">{{if .Info.Hardware}}Runs on the NVIDIA graphics card.{{else}}Runs on the processor. Slower than the graphics card.{{end}}</span></label>
<label>Rate control<select name="rate_control">{{template "options" .Modes}}</select></label>
<label id="quality"{{if eq .P.RateControl "bitrate"}} hidden{{end}}><b>Quality (<i id="mode">{{if eq .P.RateControl "cq"}}CQ{{else if eq .P.RateControl "crf"}}CRF{{else}}QP{{end}}</i>)</b><input type="number" name="quality" min="10" max="{{.Info.MaxQuality}}" value="{{.Quality}}"><span>Lower is better and bigger.</span></label>
<label id="bitrate"{{if ne .P.RateControl "bitrate"}} hidden{{end}}>Video bitrate (kbps)<input type="number" name="bitrate_k" min="200" max="200000" value="{{.Bitrate}}"><span>Average; the encoder aims for it.</span></label>
<label>Encoder preset<select name="preset">{{template "options" .Presets}}</select><span id="preset-hint"></span></label>
<label id="tune"{{if not .Info.Tunes}} hidden{{end}}>Tuning<select name="tune">{{template "options" .Tunes}}</select><span>For the kind of picture.</span></label>
<label id="aq" class="check"{{if not .Info.Hardware}} hidden{{end}}><input type="checkbox" name="aq"{{if .P.AQ}} checked{{end}}> Adaptive quantization<span>Spends bits where the eye notices. Slightly slower.</span></label>
<label>Limit height to<select name="max_height">{{template "options" .Heights}}</select><span>Never enlarges.</span></label>
<label><b>Files that are already <i class="codec">{{.Codec}}</i></b><select name="existing">{{template "options" .Existing}}</select></label>
<label><b>Re-encode <i class="codec">{{.Codec}}</i> above (Mbps)</b><input type="number" name="reencode_above" min="0" max="500" value="{{.Reencode}}"><span>0 is never.</span></label>
<label>HDR video<select name="hdr">{{template "options" .HDR}}</select><span id="hdr-hint"></span></label>
<label id="curve">Tone-mapping curve<select name="tonemapper">{{template "options" .Curves}}</select><span>Hable suits most films.</span></label>
<label class="check"><input type="checkbox" name="crop_bars"{{if .P.CropBars}} checked{{end}}> Crop black bars<span>Samples the picture first. Encoded files only.</span></label>
<label class="check"><input type="checkbox" name="deinterlace"{{if .P.Deinterlace}} checked{{end}}> Deinterlace<span>Only sources flagged as interlaced.</span></label>
<label id="ten" class="check"{{if not .Info.TenBit}} hidden{{end}}><input type="checkbox" name="ten_bit_sdr"{{if .P.TenBitSDR}} checked{{end}}> 10-bit for SDR too<span>Less banding. HDR is always 10-bit.</span></label>
<p id="dv-note" class="wide note">Dolby Vision files are left as they are.</p>
</fieldset>
<fieldset id="audio-options"><legend>Audio</legend>
<label>Languages to keep<input type="text" name="languages" value="{{.P.Languages}}"><span>Three letter codes with commas; und is untagged.</span></label>
<label>Default language<input type="text" name="default_audio" maxlength="3" value="{{.P.DefaultAudio}}" placeholder="leave as is"><span>What players start with, such as eng.</span></label>
<label class="check"><input type="checkbox" name="keep_all"{{if not .P.OnlyMatching}} checked{{end}}> If no track matches, keep all<span>So a foreign film is not left silent.</span></label>
<label class="check"><input type="checkbox" name="drop_commentary"{{if .P.DropCommentary}} checked{{end}}> Drop commentary tracks<span>Only when another track stays.</span></label>
<label class="check all"><input type="checkbox" name="process_audio"{{if not .P.CopyAudio}} checked{{end}}> Process audio<span>Off copies the tracks as they are.</span></label>
<p class="all note">For each language you keep, the file gets these tracks in this order. A source track with the same channels is used; otherwise one with more is mixed down. Nothing is ever upmixed.</p>
<div id="tracks" class="all"></div>
<div class="all"><button type="button" id="add-track">Add audio track</button></div>
<label class="check"><input type="checkbox" name="keep_other_audio"{{if .P.KeepOtherAudio}} checked{{end}}> Also keep other original tracks<span>Tracks in your languages that none above used.</span></label>
</fieldset>
<fieldset><legend>Subtitles</legend>
<label>Languages to keep<input type="text" name="sub_languages" value="{{.SubLanguages}}"><span>Three letter codes with commas; und is untagged.</span></label>
<label>Embedded subtitles<select name="subtitles">{{template "options" .Subs}}</select><span>Tracks inside the video.</span></label>
<label>External subtitle files<select name="external_subtitles">{{template "options" .Externals}}</select><span>Files beside the video. Yours are never deleted.</span></label>
<label class="check"><input type="checkbox" name="sub_keep_all"{{if .SubKeepAll}} checked{{end}}> If no track matches, keep all</label>
<label>On by default<select name="sub_default">{{template "options" .SubDefaults}}</select><span>Players turn it on by themselves.</span></label>
<label id="sub-lang">Default language<input type="text" name="sub_default_language" maxlength="3" value="{{.SubDefaultLang}}"><span>Such as eng.</span></label>
</fieldset>
<fieldset><legend>Files</legend>
<label>File types to process<input type="text" name="file_types" value="{{.Types}}"><span>Other files are left alone.</span></label>
<label>Container<select name="container">{{template "options" .Formats}}</select><span>mp4 holds text subtitles only. Same as source keeps mkv and mp4; others become mkv.</span></label>
</fieldset>
<fieldset><legend>Output and safety</legend>
<label>Check finished files<select name="verify">{{template "options" .Checks}}</select></label>
<label>If the result is not smaller<select name="if_larger">{{template "options" .Larger}}</select></label>
<label id="limit">At most this much larger (%)<input type="number" name="larger_limit" min="0" max="1000" value="{{.P.LargerLimit}}"><span>0 keeps it however large.</span></label>
<label class="check"><input type="checkbox" name="fix_timestamps"{{if .P.FixTimestamps}} checked{{end}}> Repair timestamps<span>Makes broken ones again (old AVI and TS).</span></label>
<label class="check"><input type="checkbox" name="drop_chapters"{{if .P.DropChapters}} checked{{end}}> Remove chapters</label>
</fieldset>
<button type="button" id="save" class="primary">Save profile</button>
</form>
<template id="track"><div class="track">
<label>Channels<select data-f="layout"><option value="7.1">7.1</option><option value="5.1">5.1</option><option value="stereo">Stereo</option><option value="mono">Mono</option></select></label>
<label>Codec<select data-f="codec"><option value="aac">AAC</option><option value="ac3">AC-3</option><option value="eac3">E-AC-3</option><option value="opus">Opus</option></select></label>
<label>Bitrate (kbps)<input type="number" data-f="bitrateK" min="0" max="1536"><span>0 is automatic.</span></label>
<label>Title<input type="text" data-f="title" maxlength="80" placeholder="automatic"><span>{language} is the track's language.</span></label>
<label class="downmix">Mixing down<select data-f="downmix"><option value="dialogue_boost">Boost dialogue</option><option value="plain">Plain</option></select></label>
<label class="check"><input type="checkbox" data-f="useExisting"> Copy a source track that matches</label>
<label class="check"><input type="checkbox" data-f="default"> Players start with this one</label>
<label class="check"><input type="checkbox" data-f="normalize"> Even out loudness</label>
<div class="row"><button type="button" data-do="up" title="Move up">&uarr;</button><button type="button" data-do="down" title="Move down">&darr;</button><button type="button" class="destructive" data-do="remove">Remove</button></div>
</div></template>
<script>
const form = document.getElementById('profile')
const catalog = {{.Catalog}}
const modeNames = {qp: 'Constant quality (QP)', cq: 'Constant quality (CQ)', crf: 'Constant quality (CRF)', bitrate: 'Target bitrate'}
const tuneNames = {grain: 'Grain (keeps film grain)', animation: 'Animation', fastdecode: 'Fast decode (weak devices)', film: 'Film'}
const codecNames = {hevc: 'HEVC', h264: 'H.264', av1: 'AV1'}
const byId = (id) => document.getElementById(id)
const encoder = () => catalog.find((e) => e.id === form.elements.encoder.value)
const fill = (select, pairs, chosen) => {
	select.replaceChildren(...pairs.map(([value, text]) => new Option(text, value)))
	select.value = chosen
}
// show sets what depends on the encoder, the rate control and the HDR choice.
const show = () => {
	const e = encoder(), bitrate = form.elements.rate_control.value === 'bitrate'
	byId('quality').hidden = bitrate
	byId('bitrate').hidden = !bitrate
	byId('mode').textContent = form.elements.rate_control.value.toUpperCase()
	byId('tune').hidden = !e.tunes.length
	byId('aq').hidden = !e.hardware
	byId('ten').hidden = !e.tenBit
	byId('limit').hidden = form.elements.if_larger.value !== 'keep'
	byId('curve').hidden = e.tenBit && form.elements.hdr.value !== 'tonemap'
	byId('sub-lang').hidden = form.elements.sub_default.value === 'off'
	// A stream that is not processed has its choices greyed out.
	const video = form.elements.process_video.checked, audio = form.elements.process_audio.checked
	for (const c of byId('video-options').querySelectorAll('input,select')) c.disabled = !video && c.name !== 'process_video'
	byId('dv-note').hidden = !video
	for (const c of document.querySelectorAll('#tracks input,#tracks select,#tracks button,#add-track,[name=keep_other_audio]')) c.disabled = !audio
	if (audio) byId('add-track').disabled = byId('tracks').children.length >= 8
	for (const c of document.querySelectorAll('.codec')) c.textContent = codecNames[e.codec]
	byId('encoder-hint').textContent = e.hardware ? 'Runs on the NVIDIA graphics card.' : 'Runs on the processor. Slower than the graphics card.'
	byId('preset-hint').textContent = e.id === 'libsvtav1' ? '0 is slowest and smallest, 13 fastest.' : e.hardware ? 'p1 fastest, p7 best quality.' : 'Slower presets make smaller files.'
	byId('hdr-hint').textContent = !e.tenBit ? codecNames[e.codec] + ' is 8-bit, so HDR is always turned into SDR.' : form.elements.hdr.value === 'tonemap' ? 'Turned into SDR; always re-encoded.' : 'HDR10 and HLG stay HDR (10-bit).'
}
// Changing the encoder starts its own choices afresh.
form.elements.encoder.onchange = () => {
	const e = encoder()
	fill(form.elements.rate_control, e.modes.map((m) => [m, modeNames[m]]), e.defaultMode)
	fill(form.elements.preset, e.presets.map((p) => [p, p]), e.defaultPreset)
	fill(form.elements.tune, [['', 'None'], ...e.tunes.map((t) => [t, tuneNames[t] || t])], '')
	const tonemap = [['tonemap', 'Tone-map to SDR']]
	fill(form.elements.hdr, e.tenBit ? [['keep', 'Keep HDR'], ...tonemap] : tonemap, e.tenBit ? 'keep' : 'tonemap')
	form.elements.quality.value = e.defaultQuality
	form.elements.quality.max = e.maxQuality
	form.elements.aq.checked = false
	show()
}
form.elements.rate_control.onchange = show
form.elements.hdr.onchange = show
for (const name of ['process_video', 'process_audio', 'sub_default']) form.elements[name].onchange = show
form.elements.if_larger.onchange = show

// The audio tracks are rows; their order is the order in the file.
const rows = byId('tracks'), add = byId('add-track')
const count = () => { add.disabled = !form.elements.process_audio.checked || rows.children.length >= 8 }
const addTrack = (track) => {
	const row = byId('track').content.firstElementChild.cloneNode(true)
	for (const e of row.querySelectorAll('[data-f]')) {
		if (e.type === 'checkbox') e.checked = !!track[e.dataset.f]
		else e.value = track[e.dataset.f] ?? ''
	}
	const layout = row.querySelector('[data-f=layout]'), mix = row.querySelector('.downmix')
	layout.onchange = () => { mix.hidden = layout.value !== 'stereo' }
	layout.onchange()
	row.onclick = (event) => {
		const what = event.target.dataset.do
		if (what === 'up' && row.previousElementSibling) row.previousElementSibling.before(row)
		if (what === 'down' && row.nextElementSibling) row.nextElementSibling.after(row)
		if (what === 'remove') row.remove()
		count()
	}
	rows.append(row)
	count()
}
for (const track of {{.Tracks}}) addTrack(track)
show()
add.onclick = () => addTrack({layout: 'stereo', codec: 'aac', bitrateK: 0, title: '', downmix: 'dialogue_boost', useExisting: true})
const tracks = () => [...rows.children].map((row) => {
	const track = {}
	for (const e of row.querySelectorAll('[data-f]')) {
		track[e.dataset.f] = e.type === 'checkbox' ? e.checked : e.type === 'number' ? Math.round(Number(e.value)) || 0 : e.value
	}
	return track
})
byId('save').onclick = () => {
	const values = {}
	for (const e of form.elements) {
		if (e.name) values[e.name] = e.type === 'checkbox' ? String(e.checked) : e.value
	}
	values.tracks = JSON.stringify(tracks())
	const bytes = new TextEncoder().encode(JSON.stringify(values))
	const packed = btoa(String.fromCharCode(...bytes)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
	location.href = 'store.' + packed + '.html'
}
</script>{{end}}
{{define "options"}}{{range .}}<option value="{{.Value}}"{{if .On}} selected{{end}}>{{.Label}}</option>{{end}}{{end}}`

var (
	modeNames  = map[string]string{config.RateQP: "Constant quality (QP)", config.RateCQ: "Constant quality (CQ)", config.RateCRF: "Constant quality (CRF)", config.RateBitrate: "Target bitrate"}
	tuneNames  = map[string]string{"grain": "Grain (keeps film grain)", "animation": "Animation", "fastdecode": "Fast decode (weak devices)", "film": "Film"}
	codecNames = map[string]string{config.CodecHEVC: "HEVC", config.CodecH264: "H.264", config.CodecAV1: "AV1"}
)

func choose(current string, pairs ...string) []option {
	var out []option
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, option{Value: pairs[i], Label: pairs[i+1], On: pairs[i] == current})
	}
	return out
}

func (s *site) folderNames() []string {
	var names []string
	for _, r := range s.roots {
		names = append(names, r.Name)
	}
	return names
}

func (s *site) form(p Profile) *form {
	info, ok := config.EncoderByID(p.Encoder)
	if !ok {
		info = config.Encoders[0]
		p.Encoder = info.ID
	}
	p.RateControl = cmp.Or(p.RateControl, info.DefaultMode)
	p.Preset = cmp.Or(p.Preset, info.DefaultPreset)
	hdr := cmp.Or(p.HDR, "keep")
	if !info.TenBit {
		hdr = "tonemap"
	}
	f := &form{P: p, Info: info, Codec: codecNames[info.Codec], Catalog: config.Encoders,
		Quality: cmp.Or(p.Quality, info.DefaultQuality), Bitrate: cmp.Or(p.BitrateK, defaultBitrateK), Reencode: p.ReencodeAbove}
	for _, r := range s.roots {
		f.Folders = append(f.Folders, option{Value: r.Name, Label: r.Name + " (" + r.Path + ")", On: r.Name == p.Folder})
	}
	for _, e := range config.Encoders {
		f.Encoders = append(f.Encoders, option{Value: e.ID, Label: e.Label, On: e.ID == p.Encoder})
	}
	for _, m := range info.Modes {
		f.Modes = append(f.Modes, option{Value: m, Label: modeNames[m], On: m == p.RateControl})
	}
	for _, x := range info.Presets {
		f.Presets = append(f.Presets, option{Value: x, Label: x, On: x == p.Preset})
	}
	f.Tunes = []option{{Value: "", Label: "None", On: p.Tune == ""}}
	for _, t := range info.Tunes {
		f.Tunes = append(f.Tunes, option{Value: t, Label: cmp.Or(tuneNames[t], t), On: t == p.Tune})
	}
	f.Existing = choose(cmp.Or(p.Existing, "copy"), "copy", "Copy video, apply other changes", "skip", "Skip them entirely")
	f.Heights = choose(strconv.Itoa(p.MaxHeight), "0", "No limit", "2160", "2160p (4K)", "1440", "1440p", "1080", "1080p", "720", "720p", "576", "576p", "480", "480p")
	if info.TenBit {
		f.HDR = choose(hdr, "keep", "Keep HDR", "tonemap", "Tone-map to SDR")
	} else {
		f.HDR = choose(hdr, "tonemap", "Tone-map to SDR")
	}
	f.Curves = choose(cmp.Or(p.Tonemapper, "hable"), "hable", "Hable (filmic)", "mobius", "Mobius (keeps colours)", "reinhard", "Reinhard (soft)")
	f.Formats = choose(p.Container, "mkv", "MKV (Matroska)", "mp4", "MP4", "source", "Same as source")
	f.Subs = choose(p.Subtitles, "keep", "Keep", "text_only", "Keep text subtitles only", "none", "Remove")
	f.Checks = choose(p.Verify, "full", "Decode the whole result", "sample", "Decode parts of it", "off", "No decoding")
	f.Larger = choose(cmp.Or(p.IfLarger, "original"), "original", "Use the original file instead", "keep", "Keep the result", "fail", "Treat it as a failed job")
	keep, onlyMatching, def, defLang := p.subtitleChoices()
	f.SubLanguages, f.SubKeepAll, f.SubDefaultLang = keep, !onlyMatching, defLang
	f.SubDefaults = choose(def, "off", "Nothing", "forced", "Forced only", "full", "Full subtitles")
	f.Externals = choose(cmp.Or(p.ExternalSubs, "all"), "all", "Keep all", "languages", "Keep my languages", "embed", "Embed into the video", "none", "Keep none")
	f.Types = cmp.Or(p.FileTypes, usualTypes)
	f.Tracks = p.tracks()
	return f
}

func (s *site) profileList(problem string) (int, []byte) {
	all, auto := s.q.profiles.all()
	v := view{Tab: "profiles", Title: "Profiles", Error: problem,
		Links: []link{{Text: "New profile", Href: "edit-0.html", Button: true, Kind: "primary"}}}
	for _, p := range all {
		c := card{Title: p.Name, Text: summary(p)}
		c.Links = []link{{Text: "Edit", Href: fmt.Sprintf("edit-%d.html", p.ID)}}
		if p.ID == auto {
			c.Tag = "default"
		} else {
			c.Links = append(c.Links, link{Text: "Make default", Href: fmt.Sprintf("use-%d.html", p.ID)})
		}
		if len(all) > 1 {
			c.Links = append(c.Links, link{Text: "Remove", Href: fmt.Sprintf("remove-%d.html", p.ID), Kind: "destructive"})
		}
		v.Cards = append(v.Cards, c)
	}
	return s.render(v)
}

func summary(p Profile) string {
	cfg, err := p.config()
	if err != nil {
		return "Cannot be used: " + err.Error()
	}
	v := cfg.Video
	encoder := v.Encoder
	if e, ok := config.EncoderByID(v.Encoder); ok {
		encoder = e.Label
	}
	rate := fmt.Sprintf("quality %d", v.Quality)
	if v.RateControl == config.RateBitrate {
		rate = fmt.Sprintf("%d kbps", v.BitrateK)
	}
	height := "size unchanged"
	if v.MaxHeight > 0 {
		height = fmt.Sprintf("at most %dp", v.MaxHeight)
	}
	video := fmt.Sprintf("%s, %s, preset %s, %s", encoder, rate, v.Preset, height)
	if p.CopyVideo {
		video = "Video copied"
	}
	audio := ""
	if p.CopyAudio {
		audio = "audio copied, "
	}
	subs, _, _, _ := p.subtitleChoices()
	container := p.Container
	if container == "source" {
		container = "same container as the source"
	}
	return fmt.Sprintf("%s, %s%s, keeps %s audio and %s subtitles. Works in %s.", video, audio, container, p.Languages, subs, p.Folder)
}

var profilesBack = link{Text: "Back to profiles", Href: "profiles.html"}

func (s *site) profilePage(what string, id int) (int, []byte) {
	p, ok := s.q.profiles.get(id)
	if what == "edit" && id == 0 {
		p, ok = defaultProfile(), true
		p.Name = ""
	}
	if !ok {
		return s.profileList("That profile is gone.")
	}
	switch what {
	case "edit":
		title := "Edit " + p.Name
		if id == 0 {
			title = "New profile"
		}
		return s.render(view{Tab: "profiles", Title: title, Links: []link{profilesBack}, Form: s.form(p)})
	case "remove":
		return s.render(view{Tab: "profiles", Title: "Remove " + p.Name + "?",
			Lines: []string{"Jobs already queued keep their copy of it."},
			Links: []link{{Text: "Yes, remove", Href: fmt.Sprintf("removeyes-%d.html", id), Button: true, Kind: "destructive"}, profilesBack}})
	case "removeyes":
		if err := s.q.profiles.remove(id); err != nil {
			return s.profileList(err.Error())
		}
	case "use":
		if err := s.q.profiles.use(id); err != nil {
			return s.profileList(err.Error())
		}
	}
	return s.render(view{Title: "Saved", Go: "profiles.html"})
}

// store saves the values the editor put in a page name.
func (s *site) store(packed string) (int, []byte) {
	raw, err := base64.RawURLEncoding.DecodeString(packed)
	var v map[string]string
	if err != nil || json.Unmarshal(raw, &v) != nil {
		return s.profileList("That profile could not be read; try saving it again.")
	}
	var bad []string
	number := func(key, label string) int {
		text := strings.TrimSpace(v[key])
		if text == "" {
			return 0
		}
		n, err := strconv.Atoi(text)
		if err != nil || n < 0 {
			bad = append(bad, label+" must be a whole number")
		}
		return n
	}
	p := Profile{ID: number("id", "The profile"), Name: v["name"], Folder: v["folder"], Encoder: v["encoder"],
		Quality: number("quality", "Quality"), ReencodeAbove: number("reencode_above", "Re-encode above"), MaxHeight: number("max_height", "Picture height"),
		RateControl: v["rate_control"], BitrateK: number("bitrate_k", "Video bitrate"), Preset: v["preset"], Tune: v["tune"], AQ: v["aq"] == "true",
		Existing: v["existing"], Tonemapper: v["tonemapper"], CropBars: v["crop_bars"] == "true", Deinterlace: v["deinterlace"] == "true", TenBitSDR: v["ten_bit_sdr"] == "true",
		HDR: v["hdr"], Container: v["container"], FileTypes: v["file_types"], Languages: v["languages"], OnlyMatching: v["keep_all"] == "false",
		Subtitles: v["subtitles"], Verify: v["verify"], IfLarger: v["if_larger"], LargerLimit: number("larger_limit", "The size limit"),
		FixTimestamps: v["fix_timestamps"] == "true", DropChapters: v["drop_chapters"] == "true",
		CopyVideo: v["process_video"] == "false", CopyAudio: v["process_audio"] == "false", DefaultAudio: strings.TrimSpace(v["default_audio"]),
		SubLanguages: strings.TrimSpace(v["sub_languages"]), SubOnlyMatching: v["sub_keep_all"] == "false",
		SubDefault: v["sub_default"], SubDefaultLang: strings.TrimSpace(v["sub_default_language"]),
		ExternalSubs:   strings.TrimPrefix(v["external_subtitles"], "all"),
		KeepOtherAudio: v["keep_other_audio"] == "true", DropCommentary: v["drop_commentary"] == "true", Tracks: []config.AudioTrack{}}
	if text := v["tracks"]; text != "" && json.Unmarshal([]byte(text), &p.Tracks) != nil {
		bad = append(bad, "the audio tracks could not be read")
	}
	if _, sent := v["sub_languages"]; sent && p.SubLanguages == "" {
		bad = append(bad, "list at least one subtitle language to keep")
	}
	if p.IfLarger != "keep" {
		p.LargerLimit = 0
	}
	if e, ok := config.EncoderByID(p.Encoder); ok {
		if len(e.Tunes) == 0 {
			p.Tune = ""
		}
		p.AQ = p.AQ && e.Hardware
		p.TenBitSDR = p.TenBitSDR && e.TenBit
	}
	if p.RateControl != config.RateBitrate {
		p.BitrateK = 0
	}
	if !slices.Contains(s.folderNames(), p.Folder) {
		bad = append(bad, "choose a working folder")
	}
	problem := strings.Join(bad, "; ")
	if problem == "" {
		if err := s.q.profiles.put(p); err != nil {
			problem = err.Error()
		}
	}
	if problem != "" {
		return s.render(view{Tab: "profiles", Title: "Profile not saved", Error: problem, Links: []link{profilesBack}, Form: s.form(p)})
	}
	return s.render(view{Title: "Saved", Go: "profiles.html"})
}
