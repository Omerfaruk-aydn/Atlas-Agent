package agent

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

type threeJSTopicRule struct {
	name  string
	terms []string
}

// These are narrow cues, not copies of the skills. Bodies are loaded on demand
// through the normal expertise workflow and its active-skill checks.
var threeJSTopicRules = []threeJSTopicRule{
	{"threejs-animation", []string{"animation", "animate", "animasyon", "animasyonu", "animasyonlu", "keyframe", "skeletal", "morph target", "hareketlendir"}},
	{"threejs-asset-pipeline", []string{"asset pipeline", "asset optimization", "varlik hatti", "varlik optimizasyonu", "draco", "meshopt", "ktx2"}},
	{"threejs-audio", []string{"audio", "sound", "spatial audio", "ses", "seslendirme"}},
	{"threejs-exporters", []string{"export", "exporter", "exporting", "disari aktar", "disa aktar", "disa aktarim", "serialize", "export glb"}},
	{"threejs-fundamentals", []string{"fundamentals", "getting started", "baslangic", "scene graph", "sahne grafigi", "coordinate system", "koordinat sistemi"}},
	{"threejs-geometry", []string{"geometry", "geometri", "geometrisi", "geometrisini", "buffergeometry", "vertex", "vertices", "topology", "topoloji", "mesh geometry"}},
	{"threejs-interaction", []string{"raycast", "raycaster", "picking", "pointer", "drag", "etkilesim", "etkilesimli", "surukle", "nesne sec"}},
	{"threejs-labels", []string{"label", "labels", "textgeometry", "3d text", "etiket", "etiketler", "3d metin"}},
	{"threejs-lighting", []string{"lighting", "light", "shadow", "shadows", "isik", "isiklari", "isiklandirma", "golge", "golgeler", "golgelendirme"}},
	{"threejs-loaders", []string{"loader", "loaders", "load glb", "gltfloader", "dracoloader", "car glb", "model indir", "glb", "gltf", "model yukle", "dosya yukle", "gltf yukle"}},
	{"threejs-materials", []string{"material", "materials", "pbr", "roughness", "metalness", "malzeme", "malzemeler", "malzemesi", "malzemeyi", "pürüzlülük"}},
	{"threejs-performance", []string{"performance", "optimize", "performance optimization", "performans", "optimizasyon", "draw calls", "instancing", "fps"}},
	{"threejs-physics", []string{"physics", "collision", "gravity", "rigid body", "suspension", "vehicle physics", "raycast vehicle", "surus fizigi", "araba fizigi", "rapier", "fizik", "fizigi", "carpisma", "yercekimi", "suspansiyon", "arac fizigi"}},
	{"threejs-postprocessing", []string{"postprocessing", "post processing", "effectcomposer", "bloom", "depth of field", "son isleme", "alan derinligi"}},
	{"threejs-react-three-fiber", []string{"react three fiber", "react three", "r3f", "@react-three/fiber", "react-three-fiber"}},
	{"threejs-shaders", []string{"shader", "shaders", "glsl", "tsl", "wgsl", "shader material", "golgelendirici"}},
	{"threejs-textures", []string{"texture", "textures", "texture mapping", "uv", "doku", "dokuyu", "dokusu", "dokular", "dokulari", "kaplama", "normal map"}},
	{"threejs-webxr", []string{"webxr", "virtual reality", "augmented reality", "sanal gerceklik", "artirilmis gerceklik", "vr headset"}},
}

func threeJSTopicWords(text string) string {
	text = strings.ToLower(text)
	text = strings.NewReplacer("ç", "c", "ğ", "g", "ı", "i", "ö", "o", "ş", "s", "ü", "u", "â", "a", "î", "i", "û", "u", "i̇", "i").Replace(text)
	return " " + strings.Join(strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ") + " "
}

func (a *sessionAgent) threeJSTopicHints(prompt string, guides []domainGuide) []string {
	if a.domainGuide == nil || guideSceneKind(guides) != sceneKindWeb {
		return nil
	}
	words := threeJSTopicWords(prompt)
	contains := func(s string) bool { return strings.Contains(words, threeJSTopicWords(s)) }
	explicit := false
	for _, rule := range threeJSTopicRules {
		if contains(rule.name) {
			explicit = true
			break
		}
	}
	if !explicit && (contains("css") || contains("ui") || contains("arayuz")) && !contains("scene") && !contains("sahne") && !contains("world") && !contains("dunya") && !contains("mesh") && !contains("geometri") && !contains("geometry") {
		return nil
	}
	type candidate struct {
		name  string
		score int
		order int
	}
	var found []candidate
	for i, rule := range threeJSTopicRules {
		if contains("do not use "+rule.name) || contains("don't use "+rule.name) || contains("do not load "+rule.name) || contains("unload "+rule.name) || contains("avoid "+rule.name) || contains(rule.name+" kullanma") || contains(rule.name+" kullanmayin") || contains(rule.name+" kaldir") {
			continue
		}
		score := 0
		if contains(rule.name) {
			score = 100
		}
		for _, term := range rule.terms {
			if contains(term) {
				n := len(strings.Fields(threeJSTopicWords(term)))
				if n > score {
					score = n
				}
			}
		}
		if score == 0 {
			continue
		}
		if body, ok := a.domainGuide(rule.name); !ok || strings.TrimSpace(body) == "" {
			continue
		}
		found = append(found, candidate{rule.name, score, i})
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].score != found[j].score {
			return found[i].score > found[j].score
		}
		return found[i].order < found[j].order
	})
	if len(found) == 0 {
		return nil
	}
	if len(found) > 2 {
		found = found[:2]
	}
	names := make([]string, 0, len(found))
	for _, c := range found {
		names = append(names, c.name)
	}
	return names
}

func withThreeJSTopicHints(messages []fantasy.Message, hints []string) []fantasy.Message {
	if len(hints) == 0 {
		return messages
	}
	text := fmt.Sprintf("Relevant optional Three.js expertise for this request: %s. When needed, load only the relevant skill through workflow (action expertise, expertise_action load, expertise_name); do not assume the skill is already loaded. Respect explicit user choices and disabled skills. Use the project's pinned Three.js version; check API and renderer compatibility, especially r187 versus r188, before applying examples.", strings.Join(hints, ", "))
	i := 0
	for i < len(messages) && messages[i].Role == fantasy.MessageRoleSystem {
		i++
	}
	out := make([]fantasy.Message, 0, len(messages)+1)
	out = append(out, messages[:i]...)
	out = append(out, fantasy.NewSystemMessage(text))
	out = append(out, messages[i:]...)
	return out
}
