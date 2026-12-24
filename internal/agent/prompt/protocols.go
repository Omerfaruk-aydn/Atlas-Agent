package prompt

import (
	"context"
	"embed"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const ProtocolVersion = "atlas-prompt-v5"

//go:embed protocols/*.md
var protocols embed.FS

var protocolOrder = []string{"new_project", "large_project", "planning", "long_work", "architecture", "migration", "debug", "research", "ui", "automation", "artifacts", "data_analysis", "security", "integration", "operations", "support", "platform"}

type protocolKey struct{}

// WithProtocols freezes the selected guidance for this request.
func WithProtocols(ctx context.Context, ids []string) context.Context {
	return context.WithValue(ctx, protocolKey{}, slices.Clone(ids))
}

// CanonicalProtocols validates, deduplicates and orders persisted selections.
func CanonicalProtocols(ids []string) ([]string, error) {
	for _, id := range ids {
		if !slices.Contains(protocolOrder, id) {
			return nil, fmt.Errorf("unknown prompt protocol %q", id)
		}
	}
	var out []string
	for _, id := range protocolOrder {
		if slices.Contains(ids, id) {
			out = append(out, id)
		}
	}
	return out, nil
}

// SelectProtocols chooses guidance from task intent and the selected role.
// It changes neither tool access nor the model's execution permissions.
func SelectProtocols(task, role string) []string {
	words := strings.FieldsFunc(strings.ToLower(task+" "+role), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' })
	has := func(keys ...string) bool {
		for _, key := range keys {
			if slices.Contains(words, key) {
				return true
			}
		}
		return false
	}
	selected := map[string]bool{
		"automation":    has("desktop", "computer", "browser", "masaüstü", "tarayıcı"),
		"artifacts":     has("documents", "document", "pdf", "docx", "presentations", "presentation", "pptx", "sunum", "belge", "template", "şablon"),
		"data_analysis": has("analyst", "spreadsheet", "xlsx", "csv", "analytics", "istatistik"),
		"security":      has("security", "vulnerability", "güvenlik"),
		"integration":   has("integration", "mcp", "connector", "entegrasyon"),
		"operations":    has("operations", "slack", "calendar", "takvim", "toplantı"),
		"support":       role == "it-support" || has("remote_support", "helpdesk") || containsAny(strings.ToLower(task), "uzak destek", "uzaktan destek", "remote support", "it support", "bt destek", "karşı bilgisayar", "karşıdaki bilgisayar", "bağlı bilgisayar", "destek oturumu", "support session"),
		"new_project":   startsSomethingNew(strings.FieldsFunc(strings.ToLower(task), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' })),
		"large_project": has("platform", "modules", "modüller", "modülleri", "orchestrate", "workflow", "planner", "planning", "roadmap", "mimari", "architect", "architecture") || len(task) > 1600,
		"planning":      role == "planner" || role == "orchestrator" || has("plan", "planla", "planlar", "planlama", "planning", "planner", "workplan", "roadmap", "milestone", "milestones", "strategy", "strateji"),
		"architecture":  has("architect", "architecture", "mimari", "mimarisini", "contract", "contracts", "sözleşme", "api", "backend"),
		"migration":     has("migration", "migrate", "migrasyon", "schema", "şema", "backfill", "upgrade", "sqlite", "database", "veritabanı"),
		"debug":         has("debug", "diagnose", "bug", "regression", "hata", "hatayı", "hataları", "deadlock", "race"),
		"research":      has("research", "investigate", "araştır", "araştırma", "kaynak", "sources"),
		"ui":            has("ui", "ux", "frontend", "tui", "arayüz", "arayüzü", "arayüzünü", "tasarım", "tasarımı", "tasarımını", "tasarla", "tasarlayın", "mockup", "wireframe", "prototip", "prototype", "responsive", "animation", "animasyon", "swiftui", "figma") || slices.Contains([]string{"product-designer", "visual-qa", "motion-designer"}, role),
		"platform":      has("agent_jobs", "task_board", "source_memory", "tool_pipeline", "vault", "heartbeat", "cron", "kasa", "hedef", "goal", "pipeline"),
	}
	// Long work needs the detailed work-plan procedure. It is selected for
	// requests that shape up as multi-step work: planning-style intents, a
	// long request body, or explicit work-plan language.
	selected["long_work"] = selected["new_project"] || selected["large_project"] || selected["planning"] ||
		utf8.RuneCountInString(task) > 800 ||
		containsAny(strings.ToLower(task), "work.json", "workplan", "work plan", "iş planı", "milestone", "roadmap",
			"multi-step", "multistep", "multi-file", "multifile", "end-to-end", "uçtan uca", "çok adımlı", "çok dosyalı")
	var out []string
	for _, id := range protocolOrder {
		if selected[id] {
			out = append(out, id)
		}
	}
	return out
}

func containsAny(s string, phrases ...string) bool {
	for _, p := range phrases {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}

// RenderProtocols resolves only known embedded modules in stable order.
func RenderProtocols(ids []string) (string, error) {
	var out strings.Builder
	fmt.Fprintf(&out, "<prompt_recipe version=%q>\n", ProtocolVersion)
	for _, id := range protocolOrder {
		if !slices.Contains(ids, id) {
			continue
		}
		data, err := protocols.ReadFile("protocols/" + id + ".md")
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&out, "<task_protocol name=%q>\n%s\n</task_protocol>\n", id, data)
	}
	for _, id := range ids {
		if !slices.Contains(protocolOrder, id) {
			return "", fmt.Errorf("unknown prompt protocol %q", id)
		}
	}
	out.WriteString("</prompt_recipe>")
	return out.String(), nil
}

// startsSomethingNew recognizes a request to build a new application, site,
// game or service: a verb of making together with something that is made, or
// "from scratch". A bare "build" or a fix to an existing project does not
// count.
func startsSomethingNew(words []string) bool {
	has := func(keys ...string) bool {
		for _, key := range keys {
			if slices.Contains(words, key) {
				return true
			}
		}
		return false
	}
	if has("scratch", "sıfırdan", "greenfield", "bootstrap", "scaffold") {
		return true
	}
	making := has("build", "create", "make", "develop", "yap", "yapar", "yapalım", "oluştur", "oluşturur", "kodla", "hazırla")
	made := has("app", "application", "website", "webapp", "site", "sitesi", "game", "dashboard", "platform", "saas", "cli", "backend", "frontend", "fullstack",
		"uygulama", "uygulaması", "oyun", "oyunu", "proje", "projesi", "project", "panel", "paneli", "sistem", "sistemi")
	return making && made
}
