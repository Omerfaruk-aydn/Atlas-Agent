package engineering

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIs3DRequestRecognizesThreeDWork(t *testing.T) {
	t.Parallel()
	for _, prompt := range []string{
		"Bu klasörde three.js (CDN, importmap) ile kendi kendini inşa eden bir şehir yap.",
		"Build a WebGL particle galaxy",
		"3D'de dönen bir logo yap",
		"bir 3d model oluştur: eski bir masa lambası",
		"Üç boyutlu bir oda tasarla",
		"make a voxel terrain",
		"Load the helmet.glb and show it",
		"react-three-fiber ile ürün görüntüleyici",
		"Blender'da modelle, sonra three.js sahnesinde göster",
	} {
		require.True(t, Is3DRequest(prompt), prompt)
	}
}

func TestIs3DRequestIgnoresOtherWork(t *testing.T) {
	t.Parallel()
	for _, prompt := range []string{
		"gece binaların pencereleri yansın diye CSS ekle",
		"3 dosyayı birleştir",
		"fix the login bug",
		"add 3dB of gain to the audio filter",
		"web sitesine bir arayüz ekle",
		"three tests are failing",
		"Update the d3 chart colours",
		"Write a Blender script for a low-poly tree",
		"Blender ile çok detaylı bir 3D araba modeli üret, taycan.glb olarak kaydet",
		"Unity'de 3D bir karakter kontrolcüsü yaz",
	} {
		require.False(t, Is3DRequest(prompt), prompt)
	}
}

func TestIsBlenderRequest(t *testing.T) {
	t.Parallel()
	for _, prompt := range []string{
		"Write a Blender script for a low-poly tree",
		"Blender ile çok detaylı bir 3D araba modeli üret, taycan.glb olarak kaydet",
		"open car.blend and fix the mirrors",
		"bpy ile bir sandalye modelle",
	} {
		require.True(t, IsBlenderRequest(prompt), prompt)
	}
	for _, prompt := range []string{
		"Blender'da modelle, sonra three.js sahnesinde göster",
		"three.js ile şehir yap",
		"fix the login bug",
		"the colours blend badly",
	} {
		require.False(t, IsBlenderRequest(prompt), prompt)
	}
}

func TestInferProfilePrefersThreeDOverUI(t *testing.T) {
	t.Parallel()
	prompt := "three.js ile şehir yap. Kullanıcı arayüzü: hız ayarı ve seed girişi."
	require.Equal(t, Profile3D, InferProfile(prompt))
	require.True(t, ValidProfile(Profile3D))
	require.Equal(t, "ui", InferProfile("responsive bir arayüz yap"))
}

func TestSpecialisedModellingRequests(t *testing.T) {
	t.Parallel()
	for _, prompt := range []string{
		"3D yazıcı için telefon standı tasarla, STL ver",
		"make a printable cable clip",
		"export the vase as an .stl for my resin printer",
	} {
		require.True(t, Is3DPrintRequest(prompt), prompt)
	}
	for _, prompt := range []string{"fix the login bug", "three.js ile şehir yap", "print the report"} {
		require.False(t, Is3DPrintRequest(prompt), prompt)
	}

	for _, prompt := range []string{
		"build123d ile 4 delikli bir montaj braketi",
		"send me a STEP file of the adapter",
		"CAD model of a pulley, 40 mm",
	} {
		require.True(t, IsCADRequest(prompt), prompt)
	}
	for _, prompt := range []string{"step by step, fix the tests", "the cadence of releases"} {
		require.False(t, IsCADRequest(prompt), prompt)
	}

	for _, prompt := range []string{
		"Unity için low poly bir varil modeli yap",
		"game-ready crate asset with LODs",
		"Blender ile oyun için LOD'lu araba",
	} {
		require.True(t, IsGameAssetRequest(prompt), prompt)
	}
	for _, prompt := range []string{
		"Unity'de 3D bir karakter kontrolcüsü yaz",
		"fix the Godot save system",
		"low poly three.js scene",
	} {
		require.False(t, IsGameAssetRequest(prompt), prompt)
	}
}
