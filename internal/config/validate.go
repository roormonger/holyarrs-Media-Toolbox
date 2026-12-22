package config

import (
	"errors"
	"fmt"
	"strings"
)

// Validate normalises p in place and returns the first problem found, phrased
// for the user.
func (p *Profile) Validate() error {
	p.upgrade()
	for _, l := range []struct {
		kind string
		keep *[]string
	}{{"audio", &p.Audio.Languages.Keep}, {"subtitle", &p.Subtitles.Languages.Keep}} {
		*l.keep = cleanList(*l.keep, "")
		if len(*l.keep) == 0 {
			return fmt.Errorf("list at least one %s language to keep (for example eng, und)", l.kind)
		}
		for _, code := range *l.keep {
			if !langRe.MatchString(code) {
				return fmt.Errorf("%q is not a language code (use codes like eng, und, jpn)", code)
			}
		}
	}
	p.Audio.DefaultLang = strings.ToLower(strings.TrimSpace(p.Audio.DefaultLang))
	if l := p.Audio.DefaultLang; l != "" && !langRe.MatchString(l) {
		return fmt.Errorf("%q is not a language code (use codes like eng, und, jpn)", l)
	}
	if p.Subtitles.Default == "" {
		p.Subtitles.Default = "forced"
	}
	if !oneOf(p.Subtitles.Default, "off", "forced", "full") {
		return errors.New("choose which subtitle is on by default")
	}
	p.Subtitles.DefaultLang = strings.ToLower(strings.TrimSpace(p.Subtitles.DefaultLang))
	if l := p.Subtitles.DefaultLang; p.Subtitles.Default != "off" && !langRe.MatchString(l) {
		return fmt.Errorf("%q is not a language code for the default subtitle (use codes like eng, jpn)", l)
	}
	if !oneOf(p.Video.Container, "mkv", "mp4", "source") {
		return errors.New("the container must be mkv, mp4 or the same as the source")
	}
	if p.Video.HEVCReencodeAboveMbps < 0 || p.Video.HEVCReencodeAboveMbps > 1000 {
		return errors.New("the re-encode bitrate must be between 0 and 1000 Mbps")
	}
	if err := p.Video.validateEncoder(); err != nil {
		return err
	}
	for i := range p.Audio.Tracks {
		if err := p.Audio.Tracks[i].validate(i + 1); err != nil {
			return err
		}
	}
	return nil
}
