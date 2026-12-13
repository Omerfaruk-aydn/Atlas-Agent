package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skills"
	"github.com/stretchr/testify/require"
)

func TestToolSearchSkillsQuery(t *testing.T) {
	t.Parallel()

	tool := NewToolSearchTool(ToolSearchOptions{
		Palette: func(context.Context) []fantasy.AgentTool { return nil },
		Skills: func() []*skills.Skill {
			return []*skills.Skill{
				{Name: "godot-shaders", Description: "Godot 4.7 shading language and GLSL pipelines", SkillFilePath: "/skills/godot-shaders/SKILL.md"},
				{Name: "pdf-reader", Description: "Extract tables from PDF files", SkillFilePath: "atlas://skills/pdf-reader/SKILL.md"},
				{Name: "secret-hidden", Description: "Should never appear", SkillFilePath: "/skills/hidden/SKILL.md", DisableModelInvocation: true},
			}
		},
	})

	resp, err := tool.Run(t.Context(), fantasy.ToolCall{
		Name:  ToolSearchToolName,
		Input: `{"skills_query":"pdf"}`,
	})
	require.NoError(t, err)
	require.False(t, resp.IsError)

	var out struct {
		Skills []struct {
			Name        string `json:"name"`
			Location    string `json:"location"`
			Description string `json:"description"`
		} `json:"skills"`
		TotalSkills int `json:"total_skills"`
	}
	require.NoError(t, json.Unmarshal([]byte(resp.Content), &out))
	require.Equal(t, 2, out.TotalSkills)
	require.Len(t, out.Skills, 1)
	require.Equal(t, "pdf-reader", out.Skills[0].Name)
	require.Equal(t, "atlas://skills/pdf-reader/SKILL.md", out.Skills[0].Location)
}
