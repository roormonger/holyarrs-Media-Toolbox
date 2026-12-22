package lang

import "testing"

func TestTidyNames(t *testing.T) {
	audio := Track{Name: "Inglés DD+ 5.1", Codec: "eac3", Channels: 6}
	if got, ok := TidyName(audio, "eng", true); !ok || got != "English DD+ 5.1" {
		t.Errorf("%q %v", got, ok)
	}
	// Another language than the track's, and a name not understood, stay.
	if _, ok := TidyName(audio, "fre", false); ok {
		t.Error("renamed against its language")
	}
	if _, ok := TidyName(Track{Name: "Director's cut", Codec: "aac", Channels: 2}, "eng", false); ok {
		t.Error("renamed a name it does not understand")
	}
	if got, ok := TidyName(Track{Subtitle: true, Name: "Castellano forzados", Codec: "subrip"}, "spa", true); !ok || got != "Spanish (Spain) Forced" {
		t.Errorf("%q %v", got, ok)
	}
	if got, ok := TidyChapter("Capítulo 01"); !ok || got != "Chapter 1" {
		t.Errorf("%q %v", got, ok)
	}
	if _, ok := TidyChapter("The heist"); ok {
		t.Error("renamed a real title")
	}
}
