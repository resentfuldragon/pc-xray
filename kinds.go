package main

import "strings"

const (
	kindOther uint8 = iota
	kindVideo
	kindPhoto
	kindAudio
	kindDoc
	kindArchive
	kindProgram
	numKinds
)

var kindByExt = map[string]uint8{}

func init() {
	add := func(k uint8, list string) {
		for _, e := range strings.Fields(list) {
			kindByExt[e] = k
		}
	}
	add(kindVideo, "mp4 mkv avi mov wmv m4v webm flv mpg mpeg ts m2ts mts vob 3gp ogv braw r3d mxf prproj")
	add(kindPhoto, "jpg jpeg jpe jfif png gif bmp webp tif tiff heic heif avif svg ico psd psb raw cr2 cr3 nef arw dng orf rw2 raf xcf ai")
	add(kindAudio, "mp3 wav flac aac m4a ogg opus wma aiff aif mid midi")
	add(kindDoc, "pdf doc docx xls xlsx ppt pptx txt md rtf odt ods odp csv epub mobi html htm json xml pst ost one tex log")
	add(kindArchive, "zip rar 7z tar gz bz2 xz zst iso img vhd vhdx vmdk vdi qcow2 cab wim esd bak tgz")
	add(kindProgram, "exe dll msi msix appx sys ocx drv mui pak ucas utoc vpk bsa ba2 pck forge rpf bundle assets ress unity3d jar apk so lib pdb obj node wasm bin dat cat winmd ttf otf")
}

func kindOf(name string) uint8 {
	if i := strings.LastIndexByte(name, '.'); i >= 0 && i < len(name)-1 {
		return kindByExt[strings.ToLower(name[i+1:])]
	}
	return kindOther
}

func extOf(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return strings.ToLower(name[i+1:])
	}
	return ""
}

// Parts of programs. Identical copies of these are normal and removing one
// breaks the program it belongs to, so they never count as duplicates.
var programParts = map[string]bool{}

func init() {
	for _, e := range strings.Fields("dll sys ocx drv mui pyd so cat winmd manifest pdb lib node") {
		programParts[e] = true
	}
}
