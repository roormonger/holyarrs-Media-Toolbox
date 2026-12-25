package main

import (
	_ "embed"
	"encoding/base64"
	"html/template"
)

//go:embed style.css
var styleCSS string

// The app's font, Geist, under the SIL Open Font License (fonts/LICENSE).
//
//go:embed fonts/geist-latin-wght-normal.woff2
var fontLatin []byte

//go:embed fonts/geist-latin-ext-wght-normal.woff2
var fontLatinExt []byte

//go:embed cpu.png
var cpuIcon []byte

//go:embed gpu.png
var gpuIcon []byte

// pageStyle goes inside every page: the sandboxed frame has an opaque origin,
// so a font loaded from a file of its own would be refused.
var pageStyle = template.CSS(fontFace(fontLatin, "U+0000-00FF,U+0131,U+0152-0153,U+02BB-02BC,U+02C6,U+02DA,U+02DC,U+0304,U+0308,U+0329,U+2000-206F,U+20AC,U+2122,U+2191,U+2193,U+2212,U+2215,U+FEFF,U+FFFD") +
	fontFace(fontLatinExt, "U+0100-02BA,U+02BD-02C5,U+02C7-02CC,U+02CE-02D7,U+02DD-02FF,U+1D00-1DBF,U+1E00-1E9F,U+1EF2-1EFF,U+2020,U+20A0-20AB,U+20AD-20C0,U+2113,U+2C60-2C7F,U+A720-A7FF") +
	styleCSS +
	icon("cpu", cpuIcon) + icon("gpu", gpuIcon))

// icon hands a picture to the style sheet as a mask, so it takes the text's
// colour in either theme.
func icon(class string, png []byte) string {
	return "\n.hardware i." + class + "{--icon:url(data:image/png;base64," + base64.StdEncoding.EncodeToString(png) + ")}"
}

func fontFace(font []byte, unicodes string) string {
	return "@font-face{font-family:'Geist Variable';font-weight:100 900;font-display:swap;src:url(data:font/woff2;base64," +
		base64.StdEncoding.EncodeToString(font) + ") format('woff2');unicode-range:" + unicodes + "}\n"
}
