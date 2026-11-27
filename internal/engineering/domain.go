package engineering

import (
	"slices"
	"strings"
	"unicode"
)

// Profile3D is the work profile for 3D graphics: scenes, worlds and models.
const Profile3D = "3d"

// threeDPhrases name 3D graphics work as a phrase; threeDWords as a whole
// word. Matching is on lower-case text with Turkish letters folded to ASCII.
var (
	threeDPhrases = []string{
		"three.js", "threejs", "three js", "react-three-fiber", "@react-three/",
		"babylon.js", "babylonjs", "webgl", "webgpu", "gltf",
		"3 boyutlu", "3-boyutlu", "uc boyutlu", "three-dimensional", "three dimensional",
	}
	threeDWords = []string{"3d", "r3f", "glb", "voxel", "voxels", "playcanvas"}

	// webThreeDPhrases name a real-time web 3D stack; webThreeDWords as a
	// whole word.
	webThreeDPhrases = []string{
		"three.js", "threejs", "three js", "react-three-fiber", "@react-three/",
		"babylon.js", "babylonjs", "webgl", "webgpu",
	}
	webThreeDWords = []string{"r3f", "playcanvas"}

	// dccWords name offline 3D tools (DCC applications and game engines).
	// Work in them follows their own method, not the web scene guide.
	dccPhrases = []string{"cinema 4d", "3ds max", "3dsmax", "substance painter", "unreal engine"}
	dccWords   = []string{"blender", "bpy", "maya", "houdini", "zbrush", "c4d", "unity", "unreal", "godot", "sketchup", "rhino"}
)

// Is3DRequest reports a request for 3D graphics work handled by the web
// scene method: a three.js or WebGL scene, a 3D world or game, or a 3D model.
// A request that names an offline 3D tool such as Blender, without a web 3D
// stack, is not one. It is a deterministic hint, like InferProfile; it never
// grants a tool or changes authorization.
func Is3DRequest(prompt string) bool {
	text := foldTurkish(strings.ToLower(prompt))
	words := strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if mentions(text, words, webThreeDPhrases, webThreeDWords) {
		return true
	}
	if mentions(text, words, dccPhrases, dccWords) {
		return false
	}
	return mentions(text, words, threeDPhrases, threeDWords)
}

// blenderPhrases and blenderWords name Blender modelling work.
var (
	blenderPhrases = []string{".blend", "blender.exe"}
	blenderWords   = []string{"blender", "bpy"}
)

// IsBlenderRequest reports a request for modelling in Blender, the work the
// Blender modelling guide covers. A request that also names a web 3D stack
// is web 3D work (Is3DRequest), with Blender as a side tool.
func IsBlenderRequest(prompt string) bool {
	text := foldTurkish(strings.ToLower(prompt))
	words := strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if mentions(text, words, webThreeDPhrases, webThreeDWords) {
		return false
	}
	return mentions(text, words, blenderPhrases, blenderWords)
}

// Phrases and whole words for the specialised 3D guides.
var (
	printPhrases = []string{
		"3d print", "3d-print", "3d yazici", "3d baski", "3 boyutlu yazici", "3 boyutlu baski", "printable", "yazicidan bas",
		"yazicida bas", ".stl", ".3mf", "stl dosya", "stl file", "slicer", "filament", "resin print", "recine",
	}
	printWords = []string{"stl", "3mf", "fdm", "sla", "printability"}

	cadPhrases = []string{
		"build123d", "cadquery", ".step", "step file", "step dosya", ".stp", "parametric cad", "parametrik cad", "cad model",
		"teknik resim", "mekanik parca", "mechanical part", "freecad", "openscad", "machined part", "talasli",
	}
	cadWords = []string{"cad", "iges", "openscad", "freecad"}

	gamePhrases = []string{
		"game asset", "game-ready", "game ready", "oyun icin", "oyunda kullan", "oyun varlig", "oyun modeli", "low poly", "low-poly",
		"lowpoly", "poly budget", "polygon budget", "poligon butce", "texel density", "uv unwrap", "normal map bake",
	}
	gameWords = []string{"lod", "lods", "unity", "unreal", "godot", "fbx"}

	// modelWordPrefixes start words that ask for a 3D model.
	modelWordPrefixes = []string{"model", "mesh", "asset", "prop"}
)

func requestWords(prompt string) (string, []string) {
	text := foldTurkish(strings.ToLower(prompt))
	return text, strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// Is3DPrintRequest reports a request for a model meant for 3D printing.
func Is3DPrintRequest(prompt string) bool {
	text, words := requestWords(prompt)
	if mentions(text, words, webThreeDPhrases, webThreeDWords) {
		return false
	}
	return mentions(text, words, printPhrases, printWords)
}

// IsCADRequest reports a request for a dimensioned mechanical or CAD part.
func IsCADRequest(prompt string) bool {
	text, words := requestWords(prompt)
	if mentions(text, words, webThreeDPhrases, webThreeDWords) {
		return false
	}
	return mentions(text, words, cadPhrases, cadWords)
}

// IsGameAssetRequest reports a request for a 3D model made for a game
// engine: a polygon budget, UVs, LODs.
func IsGameAssetRequest(prompt string) bool {
	text, words := requestWords(prompt)
	if mentions(text, words, webThreeDPhrases, webThreeDWords) || !mentions(text, words, gamePhrases, gameWords) {
		return false
	}
	if mentions(text, words, blenderPhrases, blenderWords) {
		return true
	}
	return slices.ContainsFunc(words, func(w string) bool {
		return slices.ContainsFunc(modelWordPrefixes, func(p string) bool { return strings.HasPrefix(w, p) })
	})
}

func mentions(text string, words, phrases, wholeWords []string) bool {
	for _, phrase := range phrases {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	for _, word := range words {
		if slices.Contains(wholeWords, word) {
			return true
		}
	}
	return false
}

var turkishFold = strings.NewReplacer("ç", "c", "ğ", "g", "ı", "i", "ö", "o", "ş", "s", "ü", "u", "i̇", "i")

func foldTurkish(s string) string { return turkishFold.Replace(s) }
