package config

import (
	"errors"
	"fmt"
)

// Validate normalises p in place and returns the first problem found, phrased
// for the user.
func (p *Profile) Validate() error {
	p.upgrade()
	p.Languages.Keep = cleanList(p.Languages.Keep, "")
	if len(p.Languages.Keep) == 0 {
		return errors.New("list at least one language to keep (for example eng, und)")
	}
	for _, l := range p.Languages.Keep {
		if !langRe.MatchString(l) {
			return fmt.Errorf("%q is not a language code (use codes like eng, und, jpn)", l)
		}
	}
	if !oneOf(p.Video.Container, "mkv", "mp4") {
		return errors.New("the container must be mkv or mp4")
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
