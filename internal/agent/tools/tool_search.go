package tools

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/schema"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skills"
)

const ToolSearchToolName = "tool_search"

const (
	toolSearchDefaultLimit = 5
	toolSearchMaxLimit     = 20
	toolSearchMaxQuery     = 256
	toolSearchMaxNames     = 16
	// toolSearchMaxDetails bounds the descriptions or schemas in one reply.
	toolSearchMaxDetails = 4
	// toolSearchDetailBrief bounds a description repeated in a detail reply.
	toolSearchDetailBrief = 600
	// toolSearchSchemaBrief bounds an input schema repeated in a detail reply;
	// a larger one is summarized by its parameter names.
	toolSearchSchemaBrief = 2000
	// toolSearchLoadScore is the relevance a query result needs before it is
	// loaded. Name and category matches qualify; a single incidental word
	// in a long description does not.
	toolSearchLoadScore = 25
)

//go:embed tool_search.md
var toolSearchDescription string

type ToolSearchParams struct {
	Query       string   `json:"query,omitempty" description:"Short capability words in English or the user's language, e.g. \"browser screenshot\", \"git diff\", \"masaüstü pencere\"."`
	Names       []string `json:"names,omitempty" description:"Exact tool names to load, e.g. [\"browser\"]. Use names listed in the deferred tool index."`
	SkillsQuery string   `json:"skills_query,omitempty" description:"Search installed skills by keyword to inspect descriptions and SKILL.md paths for view."`
	Action      string   `json:"action,omitempty" description:"Optional sub-action name for mega-tools (e.g. 'click', 'status') to return only that action's scoped schema."`
	Compact     bool     `json:"compact,omitempty" description:"If true, return a compact parameter/action directory instead of the full schema."`
	Limit       int      `json:"limit,omitempty" description:"Maximum query results, 1-20; default 5."`
	Detail      string   `json:"detail,omitempty" description:"summary (default), description or schema. Details require exact names (up to 4 per reply; the rest are listed for a follow-up call) and return the live authorized tool definition without running it."`
}

// ToolSearchOptions wires tool_search to the live authorized palette of the
// calling agent.
type ToolSearchOptions struct {
	// Palette returns the agent's current authorized tools. It is called
	// on every search, so a disabled tool or disconnected MCP server is
	// never found.
	Palette func(context.Context) []fantasy.AgentTool
	// Deferred reports whether schemas outside the core palette are loaded
	// on demand. When false every authorized tool is already loaded.
	Deferred func(context.Context) bool
	// Load records tools to expose from the next step on. It must not run
	// them or grant anything.
	Load func(context.Context, []string) error
	// Observe, when set, is told how each capability query ended: how
	// many results it had and how many closest-match suggestions. It is
	// for harness statistics and must not affect the search.
	Observe func(ctx context.Context, query string, results, closest int)
	// Protocol returns the procedure that governs a tool, if any. With a
	// stable tool list it is returned with the tool's instructions, since
	// the system prompt does not change to carry it.
	Protocol func(name string) string
	// Skills returns active skills for lazy skill discovery via skills_query.
	Skills func() []*skills.Skill
}

type skillSearchResult struct {
	Name        string `json:"name"`
	Location    string `json:"location"`
	Description string `json:"description"`
}

type toolSearchResult struct {
	Name     string `json:"name"`
	Category string `json:"category"`
	Summary  string `json:"summary"`
	Loaded   bool   `json:"loaded"`
}

// NewToolSearchTool searches the current authorized palette, never all
// tools, and returns short summaries instead of schemas.
func NewToolSearchTool(opts ToolSearchOptions) fantasy.AgentTool {
	return fantasy.NewParallelAgentTool(ToolSearchToolName, toolSearchDescription, func(ctx context.Context, p ToolSearchParams, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
		if p.Detail != "" && p.Detail != "summary" && p.Detail != "description" && p.Detail != "schema" {
			return fantasy.NewTextErrorResponse("detail must be summary, description or schema"), nil
		}
		if p.Detail == "description" || p.Detail == "schema" {
			if len(p.Names) < 1 || p.Query != "" {
				return fantasy.NewTextErrorResponse("description/schema detail requires exact names and no query"), nil
			}
		}
		query := slices.DeleteFunc(searchTokens(p.Query), func(word string) bool { return slices.Contains(searchStopwords, word) })
		skillsQuery := strings.TrimSpace(p.SkillsQuery)
		if len(p.Query) > toolSearchMaxQuery || len(p.SkillsQuery) > toolSearchMaxQuery || len(p.Names) > toolSearchMaxNames || p.Limit < 0 || p.Limit > toolSearchMaxLimit {
			return fantasy.NewTextErrorResponse(fmt.Sprintf("query must be at most %d bytes, names at most %d entries and limit 1-%d", toolSearchMaxQuery, toolSearchMaxNames, toolSearchMaxLimit)), nil
		}
		if len(query) == 0 && len(p.Names) == 0 && skillsQuery == "" {
			return fantasy.NewTextErrorResponse(`provide a capability query such as {"query":"browser"}, exact names such as {"names":["browser"]}, or {"skills_query":"pdf"}`), nil
		}
		if p.Limit == 0 {
			p.Limit = toolSearchDefaultLimit
		}
		if len(query) == 0 && len(p.Names) == 0 && skillsQuery != "" {
			out, err := buildSkillSearchResponse(opts.Skills, skillsQuery, p.Limit)
			if err != nil {
				return fantasy.ToolResponse{}, err
			}
			return fantasy.NewTextResponse(out), nil
		}
		deferred := opts.Deferred != nil && opts.Deferred(ctx)
		palette := ScopeToolsForDesktop(ctx, opts.Palette(ctx))
		// A query made only of exact tool names asks for those tools. Treat it
		// like names, so related tools that merely share a word are listed
		// as suggestions instead of being loaded alongside.
		names := p.Names
		if exact := exactNameQuery(p.Query, palette); len(exact) > 0 {
			names = slices.Concat(names, exact)
		}

		type candidate struct {
			info  fantasy.ToolInfo
			score int
		}
		var named []fantasy.ToolInfo
		var ranked []candidate
		available := map[string]bool{}
		for _, tool := range palette {
			if err := ctx.Err(); err != nil {
				return fantasy.ToolResponse{}, err
			}
			info := tool.Info()
			if info.Name == ToolSearchToolName {
				continue
			}
			available[info.Name] = true
			if slices.Contains(names, info.Name) {
				named = append(named, info)
				continue
			}
			if len(query) > 0 {
				if score := toolSearchScore(info, query); score > 0 {
					ranked = append(ranked, candidate{info, score})
				}
			}
		}
		slices.SortFunc(ranked, func(a, b candidate) int {
			if a.score != b.score {
				return b.score - a.score
			}
			return strings.Compare(a.info.Name, b.info.Name)
		})
		total := len(ranked)
		ranked = ranked[:min(len(ranked), p.Limit)]

		var load []string
		results := make([]toolSearchResult, 0, len(named)+len(ranked))
		for _, info := range named {
			load = append(load, info.Name)
			results = append(results, toolSearchResult{info.Name, ToolCategory(info.Name), toolSummary(info.Description), true})
		}
		exactRequest := len(names) > len(p.Names)
		for _, c := range ranked {
			strong := !exactRequest && c.score >= toolSearchLoadScore
			if strong {
				load = append(load, c.info.Name)
			}
			results = append(results, toolSearchResult{c.info.Name, ToolCategory(c.info.Name), toolSummary(c.info.Description), strong || !deferred})
		}
		if deferred && len(load) > 0 && opts.Load != nil {
			if err := opts.Load(ctx, load); err != nil {
				return fantasy.NewTextErrorResponse("could not load tool schemas: " + err.Error()), nil
			}
		}

		var unknown []string
		for _, name := range p.Names {
			if !available[name] && name != ToolSearchToolName {
				unknown = append(unknown, name)
			}
		}
		next := "All listed tools are already callable."
		full, stable := fullSchemas(ctx)
		if deferred && stable {
			next = "Every enabled tool is callable now. Your tool list shows a short schema for tools not loaded at the start of the turn; the full instructions of the tools loaded here are in details. Follow them as if they were the tool's own definition. To read another listed tool's instructions, call tool_search with its exact name in names."
		} else if deferred {
			next = "Tools with loaded=true become callable on your next step with their full schemas. To load a listed tool with loaded=false, call tool_search with its exact name in names."
		}
		response := map[string]any{"results": results, "total_matches": total + len(named), "next": next}
		if deferred && stable && p.Detail != "description" && p.Detail != "schema" {
			details, later, err := inlineInstructions(palette, load, full, opts.Protocol, p.Action, p.Compact)
			if err != nil {
				return fantasy.ToolResponse{}, err
			}
			if len(details) > 0 {
				response["details"] = details
			}
			if len(later) > 0 {
				response["details_later"] = later
				response["details_note"] = fmt.Sprintf("Instructions come for %d tools per call; call tool_search again with these names for theirs.", toolSearchMaxDetails)
			}
		}
		if p.Detail == "description" || p.Detail == "schema" {
			details := map[string]any{}
			var later []string
			for _, info := range named {
				// Details are large; more than a few per call would crowd
				// the context. The rest still load, and their details come
				// with the next call instead of an error that loads nothing.
				if len(details) == toolSearchMaxDetails {
					later = append(later, info.Name)
					continue
				}
				// Every named tool is advertised with its complete definition
				// (now, or from the next step once loaded), so repeating it
				// here would send the same text twice on every later request.
				// Long descriptions are given as a brief with a pointer.
				description := info.Description
				if stable && !slices.Contains(full, info.Name) {
					entry, err := toolInstructions(info, opts.Protocol)
					if err != nil {
						return fantasy.ToolResponse{}, err
					}
					details[info.Name] = entry
					continue
				}
				if len(description) > toolSearchDetailBrief {
					description = validUTF8Prefix(description, toolSearchDetailBrief) + "… [complete text: this tool's own definition, attached from your next step]"
				}
				entry := map[string]any{"description": description}
				if p.Detail == "schema" {
					if strings.TrimSpace(p.Action) != "" || p.Compact {
						compactEntry, err := buildCompactToolInstructions(info, p.Action, p.Compact, opts.Protocol)
						if err != nil {
							return fantasy.ToolResponse{}, err
						}
						details[info.Name] = compactEntry
						continue
					}
					data, err := json.Marshal(map[string]any{"type": "object", "properties": info.Parameters, "required": info.Required})
					if err != nil {
						return fantasy.ToolResponse{}, err
					}
					var definition map[string]any
					if err := json.Unmarshal(data, &definition); err != nil {
						return fantasy.ToolResponse{}, err
					}
					schema.Normalize(definition)
					entry["input_schema"] = definition
					if encoded, err := json.Marshal(definition); err == nil && len(encoded) > toolSearchSchemaBrief {
						params := slices.Sorted(maps.Keys(info.Parameters))
						entry["input_schema"] = map[string]any{
							"parameters": params,
							"required":   info.Required,
							"note":       "full schema with every field description is attached to this tool's own definition from your next step",
						}
					}
					entry["schema_scope"] = "authorized definition; the advertised schema may be narrowed until related tools are loaded"
				}
				details[info.Name] = entry
			}
			response["details"] = details
			if len(later) > 0 {
				response["details_later"] = later
				response["details_note"] = fmt.Sprintf("Details come for %d tools per call; call tool_search again with these names and the same detail for theirs.", toolSearchMaxDetails)
			}
		}
		if len(unknown) > 0 {
			response["unavailable"] = unknown
			response["unavailable_reason"] = "not an enabled tool for this agent; it may be disabled, not allowed or disconnected"
		}
		var closest []toolSearchResult
		if len(results) == 0 {
			response["next"] = "No enabled tool matched. Try a broader capability word (for example file, shell, web, browser, desktop, git, test, memory) or continue with the loaded tools."
			if len(query) > 0 {
				for _, info := range closestTools(palette, query) {
					closest = append(closest, toolSearchResult{info.Name, ToolCategory(info.Name), toolSummary(info.Description), !deferred})
				}
				if len(closest) > 0 {
					response["closest"] = closest
					response["next"] = "No tool matched every word, but these are spelled like your request. If one fits, load it with its exact name in names; otherwise try a broader capability word or continue with the loaded tools."
				}
			}
		}
		if opts.Observe != nil && strings.TrimSpace(p.Query) != "" {
			opts.Observe(ctx, strings.TrimSpace(p.Query), len(results), len(closest))
		}
		if skillsQuery != "" {
			if skillMatches := searchSkillResults(opts.Skills, skillsQuery, p.Limit); len(skillMatches) > 0 {
				response["skills"] = skillMatches
			}
		}
		data, err := json.Marshal(response)
		if err != nil {
			return fantasy.ToolResponse{}, err
		}
		return fantasy.NewTextResponse(string(data)), nil
	})
}

func searchSkillResults(provider func() []*skills.Skill, query string, limit int) []skillSearchResult {
	if provider == nil {
		return nil
	}
	found := skills.Search(provider(), query, limit)
	out := make([]skillSearchResult, 0, len(found))
	for _, s := range found {
		out = append(out, skillSearchResult{
			Name:        s.Name,
			Location:    s.SkillFilePath,
			Description: s.Description,
		})
	}
	return out
}

func buildSkillSearchResponse(provider func() []*skills.Skill, query string, limit int) (string, error) {
	total := 0
	if provider != nil {
		for _, s := range provider() {
			if !s.DisableModelInvocation {
				total++
			}
		}
	}
	matches := searchSkillResults(provider, query, limit)
	note := "Read any matching skill location with view to load its instructions."
	if len(matches) == 0 {
		note = "No installed skill matched. Try a broader keyword or continue directly."
	}
	data, err := json.Marshal(map[string]any{
		"skills":       matches,
		"total_skills": total,
		"next":         note,
	})
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// exactNameQuery returns the palette tools a query names when every word of
// the query is an exact tool name, ignoring case. Any other word makes it a
// capability search and the result is empty.
func exactNameQuery(query string, palette []fantasy.AgentTool) []string {
	words := strings.FieldsFunc(query, func(r rune) bool { return unicode.IsSpace(r) || r == ',' })
	if len(words) == 0 {
		return nil
	}
	var out []string
	for _, word := range words {
		i := slices.IndexFunc(palette, func(tool fantasy.AgentTool) bool {
			name := tool.Info().Name
			return name != ToolSearchToolName && strings.EqualFold(name, word)
		})
		if i < 0 {
			return nil
		}
		if name := palette[i].Info().Name; !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// inlineInstructions returns the instructions of the tools a search loaded
// that the request advertises with a short schema, a few per reply.
func inlineInstructions(palette []fantasy.AgentTool, load, full []string, protocol func(string) string, action string, forceCompact bool) (map[string]any, []string, error) {
	details := map[string]any{}
	var later []string
	for _, tool := range palette {
		info := tool.Info()
		if !slices.Contains(load, info.Name) || slices.Contains(full, info.Name) {
			continue
		}
		if len(details) == toolSearchMaxDetails {
			later = append(later, info.Name)
			continue
		}
		entry, err := buildCompactToolInstructions(info, action, forceCompact, protocol)
		if err != nil {
			return nil, nil, err
		}
		details[info.Name] = entry
	}
	return details, later, nil
}

// toolInstructions is a tool's complete definition: its description, its
// full input schema and the procedure that governs it, if any.
func toolInstructions(info fantasy.ToolInfo, protocol func(string) string) (map[string]any, error) {
	data, err := json.Marshal(map[string]any{"type": "object", "properties": info.Parameters, "required": info.Required})
	if err != nil {
		return nil, err
	}
	var definition map[string]any
	if err := json.Unmarshal(data, &definition); err != nil {
		return nil, err
	}
	schema.Normalize(definition)
	entry := map[string]any{"description": info.Description, "input_schema": definition}
	if protocol != nil {
		if text := protocol(info.Name); text != "" {
			entry["protocol"] = text
		}
	}
	return entry, nil
}
